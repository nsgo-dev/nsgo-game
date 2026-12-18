package editor

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// ErrNoLocalization is returned by localization edits when the Localization panel has no tables open.
var ErrNoLocalization = errors.New("editor: no localization tables open")

// MissingTranslation identifies a (locale, key) cell that lacks a translation in the Localization panel.
type MissingTranslation struct {
	Locale string
	Key    string
	Plural bool
}

// LocalizationImportChangeKind classifies whether an imported cell fills a previously empty/new cell or updates an existing translation.
type LocalizationImportChangeKind string

const (
	// LocalizationImportAdd marks a cell that was previously empty or new.
	LocalizationImportAdd LocalizationImportChangeKind = "add"
	// LocalizationImportUpdate marks a cell whose existing non-empty translation will be replaced.
	LocalizationImportUpdate LocalizationImportChangeKind = "update"
)

// LocalizationImportChange describes one cell change staged in a LocalizationImportPreview.
type LocalizationImportChange struct {
	Locale         string
	Key            string
	PluralCategory string
	Before         string
	After          string
	Kind           LocalizationImportChangeKind
}

// LocalizationImportPreview holds the validated cell-level diff staged by PreviewLocalizationImport
// before ApplyLocalizationImport commits it as a single undoable step.
type LocalizationImportPreview struct {
	SourcePath string
	Format     string
	Locales    []string
	Changes    []LocalizationImportChange
	Fuzzy      []string
	next       *localizationState
}

// pluralCategories lists the six CLDR plural categories in canonical order.
var pluralCategories = []string{"zero", "one", "two", "few", "many", "other"}

// localizationState holds the open per-locale string tables edited by the Localization panel.
type localizationState struct {
	dir     string
	locales []string
	// keys maps every message key row to true for CLDR plural keys and false for simple strings.
	keys    map[string]bool
	strings map[string]map[string]string
	plurals map[string]map[string]l10n.PluralForms
	// saved records the last opened or saved canonical YAML bytes per locale, used for dirty checks and removing deleted locale files on save.
	saved         map[string][]byte
	loading       bool
	lastErr       error
	previewOpen   bool
	previewArgs   string
	pendingImport *LocalizationImportPreview
}

func newLocalizationState(dir string) *localizationState {
	return &localizationState{
		dir:     dir,
		keys:    make(map[string]bool),
		strings: make(map[string]map[string]string),
		plurals: make(map[string]map[string]l10n.PluralForms),
		saved:   make(map[string][]byte),
	}
}

func (s *localizationState) clone() *localizationState {
	if s == nil {
		return nil
	}
	c := &localizationState{
		dir:         s.dir,
		locales:     slices.Clone(s.locales),
		keys:        maps.Clone(s.keys),
		strings:     make(map[string]map[string]string, len(s.strings)),
		plurals:     make(map[string]map[string]l10n.PluralForms, len(s.plurals)),
		saved:       make(map[string][]byte, len(s.saved)),
		previewOpen: s.previewOpen,
		previewArgs: s.previewArgs,
	}
	for loc, m := range s.strings {
		c.strings[loc] = maps.Clone(m)
	}
	for loc, m := range s.plurals {
		c.plurals[loc] = maps.Clone(m)
	}
	for loc, raw := range s.saved {
		c.saved[loc] = bytes.Clone(raw)
	}
	return c
}

func (s *localizationState) hasLocale(loc string) bool {
	return slices.Contains(s.locales, loc)
}

func (s *localizationState) tableFor(loc string) *l10n.StringTable {
	t := &l10n.StringTable{
		Version: l10n.StringTableVersion,
		Locale:  loc,
	}
	if sm := s.strings[loc]; len(sm) > 0 {
		t.Strings = make(map[string]string, len(sm))
		for k, v := range sm {
			if isPlural, ok := s.keys[k]; ok && !isPlural && v != "" {
				t.Strings[k] = v
			}
		}
		if len(t.Strings) == 0 {
			t.Strings = nil
		}
	}
	if pm := s.plurals[loc]; len(pm) > 0 {
		t.Plurals = make(map[string]l10n.PluralForms, len(pm))
		for k, forms := range pm {
			if isPlural, ok := s.keys[k]; ok && isPlural && forms != (l10n.PluralForms{}) {
				t.Plurals[k] = forms
			}
		}
		if len(t.Plurals) == 0 {
			t.Plurals = nil
		}
	}
	return t
}

func (s *localizationState) isMissing(loc, key string) bool {
	isPlural, ok := s.keys[key]
	if !ok || !s.hasLocale(loc) {
		return false
	}
	if isPlural {
		forms := s.plurals[loc][key]
		return forms.Other == ""
	}
	return s.strings[loc][key] == ""
}

// l10nCmd applies a reversible edit to Editor.l10n.
type l10nCmd struct {
	ed            *Editor
	label         string
	before, after *localizationState
}

func (c *l10nCmd) Label() string { return c.label }
func (c *l10nCmd) Do()           { c.ed.l10n = c.after.clone() }
func (c *l10nCmd) Undo()         { c.ed.l10n = c.before.clone() }

func (e *Editor) swapLocalization(label string, next *localizationState) {
	if next != nil {
		next.lastErr = nil
	}
	e.History.Execute(&l10nCmd{
		ed:     e,
		label:  label,
		before: e.l10n.clone(),
		after:  next.clone(),
	})
}

func (e *Editor) openDefaultLocalizations() error {
	if e.ProjectPath != "" {
		dir := filepath.Join(filepath.Dir(e.ProjectPath), "locales")
		if err := e.OpenLocalizations(dir); err != nil {
			return err
		}
		if len(e.LocalizationLocales()) == 0 {
			return e.AddLocalizationLocale("en")
		}
		return nil
	}
	return e.NewLocalizations("", "en")
}

// LocalizationOpen reports whether the Localization panel currently has a workspace open.
func (e *Editor) LocalizationOpen() bool {
	return e != nil && e.l10n != nil
}

// LocalizationDir returns the directory where the open localization YAML files live, or "".
func (e *Editor) LocalizationDir() string {
	if e == nil || e.l10n == nil {
		return ""
	}
	return e.l10n.dir
}

// LocalizationError returns the most recent error encountered in the Localization panel, or nil.
func (e *Editor) LocalizationError() error {
	if e == nil || e.l10n == nil {
		return nil
	}
	return e.l10n.lastErr
}

// ClearLocalizationError clears any error banner currently displayed in the Localization panel.
func (e *Editor) ClearLocalizationError() {
	if e == nil || e.l10n == nil || e.l10n.lastErr == nil {
		return
	}
	e.l10n.lastErr = nil
	e.notify()
}

// LocalizationLoading reports whether the Localization panel is currently loading tables.
func (e *Editor) LocalizationLoading() bool {
	return e != nil && e.l10n != nil && e.l10n.loading
}

// SetLocalizationLoading updates the Localization panel's loading state and notifies listeners.
func (e *Editor) SetLocalizationLoading(loading bool) {
	if e == nil || e.l10n == nil || e.l10n.loading == loading {
		return
	}
	e.l10n.loading = loading
	e.notify()
}

// LocalizationPreviewOpen reports whether the Localization panel's message preview bar is visible.
func (e *Editor) LocalizationPreviewOpen() bool {
	return e != nil && e.l10n != nil && e.l10n.previewOpen
}

// SetLocalizationPreviewOpen toggles the Localization panel's message preview bar and notifies listeners.
func (e *Editor) SetLocalizationPreviewOpen(open bool) {
	if e == nil || e.l10n == nil || e.l10n.previewOpen == open {
		return
	}
	e.l10n.previewOpen = open
	e.notify()
}

// LocalizationPreviewArgs returns the raw sample arguments string entered in the Localization panel preview bar (for example "name=Ada, count=3, g=female").
func (e *Editor) LocalizationPreviewArgs() string {
	if e == nil || e.l10n == nil {
		return ""
	}
	return e.l10n.previewArgs
}

// SetLocalizationPreviewArgs updates the sample arguments string used to preview messages in the Localization panel and notifies listeners.
func (e *Editor) SetLocalizationPreviewArgs(raw string) {
	if e == nil || e.l10n == nil || e.l10n.previewArgs == raw {
		return
	}
	e.l10n.previewArgs = raw
	e.notify()
}

// LocalizationPreview formats (locale, key) from the currently open localization workspace using args, resolving inline plurals, select choices, styled placeholders, and {@key} references. It returns an error if the template for (locale, key) is malformed or participates in a {@key} cycle.
func (e *Editor) LocalizationPreview(locale, key string, args ...l10n.Arg) (string, error) {
	if e == nil || e.l10n == nil {
		return "", ErrNoLocalization
	}
	loc := l10n.NormalizeLocale(locale)
	if !e.l10n.hasLocale(loc) {
		return "", fmt.Errorf("editor: locale %q not found", locale)
	}
	isPlural, exists := e.l10n.keys[key]
	if !exists {
		return "", fmt.Errorf("editor: localization key %q not found", key)
	}

	if isPlural {
		forms := e.l10n.plurals[loc][key]
		var tmplErr error
		forms.EachForm(func(cat l10n.PluralCategory, tmpl string) {
			if tmplErr != nil {
				return
			}
			if err := l10n.ValidateTemplate(tmpl); err != nil {
				tmplErr = fmt.Errorf("%s: %w", cat, err)
			}
		})
		if tmplErr != nil {
			return "", tmplErr
		}
	} else {
		if tmpl := e.l10n.strings[loc][key]; tmpl != "" {
			if err := l10n.ValidateTemplate(tmpl); err != nil {
				return "", err
			}
		}
	}

	fallback := ""
	if e.l10n.hasLocale("en") {
		fallback = "en"
	} else if len(e.l10n.locales) > 0 {
		fallback = e.l10n.locales[0]
	}

	tables := make([]*l10n.StringTable, 0, len(e.l10n.locales))
	cat := l10n.NewCatalog(fallback)
	for _, l := range e.l10n.locales {
		tbl := e.l10n.tableFor(l)
		tables = append(tables, tbl)
		for k, v := range tbl.Strings {
			cat.Set(l, k, v)
		}
		for k, forms := range tbl.Plurals {
			cat.SetPlural(l, k, forms)
		}
	}
	for _, ri := range l10n.CheckMessageRefs(tables...) {
		if ri.Kind == l10n.RefIssueCycle && ri.Locale == loc && slices.Contains(ri.Cycle, key) {
			return "", fmt.Errorf("cyclic reference: %s", strings.Join(ri.Cycle, " -> "))
		}
	}

	return cat.Format(loc, key, args...), nil
}

// LocalizationPreviewWithSampleArgs formats (locale, key) using the panel's current LocalizationPreviewArgs string.
func (e *Editor) LocalizationPreviewWithSampleArgs(locale, key string) (string, error) {
	return e.LocalizationPreview(locale, key, parseLocalizationPreviewArgs(e.LocalizationPreviewArgs())...)
}

func parseLocalizationPreviewArgs(raw string) []l10n.Arg {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := splitLocalizationPreviewArgs(raw)
	args := make([]l10n.Arg, 0, len(parts))
	for _, part := range parts {
		name, val, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		val = strings.TrimSpace(val)
		if name == "" {
			continue
		}
		if unquoted, quoted := unquotePreviewArg(val); quoted {
			args = append(args, l10n.Param(name, unquoted))
			continue
		}
		if iv, err := strconv.ParseInt(val, 10, 64); err == nil {
			args = append(args, l10n.Param(name, iv))
			continue
		}
		if fv, err := strconv.ParseFloat(val, 64); err == nil && !math.IsNaN(fv) && !math.IsInf(fv, 0) {
			args = append(args, l10n.Param(name, fv))
			continue
		}
		args = append(args, l10n.Param(name, val))
	}
	return args
}

// splitLocalizationPreviewArgs splits raw on commas and semicolons outside
// single- or double-quoted strings, honoring backslash escapes inside quotes.
func splitLocalizationPreviewArgs(raw string) []string {
	var parts []string
	var quote byte
	escaped := false
	start := 0
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
		case ',', ';':
			parts = append(parts, raw[start:i])
			start = i + 1
		}
	}
	parts = append(parts, raw[start:])
	return parts
}

func unquotePreviewArg(val string) (string, bool) {
	if len(val) < 2 {
		return val, false
	}
	q := val[0]
	if (q != '"' && q != '\'') || val[len(val)-1] != q {
		return val, false
	}
	inner := val[1 : len(val)-1]
	if !strings.ContainsRune(inner, '\\') {
		return inner, true
	}
	var b strings.Builder
	b.Grow(len(inner))
	for i := 0; i < len(inner); i++ {
		if inner[i] == '\\' && i+1 < len(inner) {
			next := inner[i+1]
			if next == q || next == '\\' {
				b.WriteByte(next)
				i++
				continue
			}
		}
		b.WriteByte(inner[i])
	}
	return b.String(), true
}

func (e *Editor) reportLocalizationError(err error) {
	if err == nil {
		return
	}
	if e.l10n != nil {
		e.l10n.lastErr = err
	}
	e.report(err)
}

// NewLocalizations opens a fresh localization workspace targeting dir with the given BCP-47 locales (sorted and deduplicated) as an undoable command.
func (e *Editor) NewLocalizations(dir string, locales ...string) error {
	if e.playing {
		return ErrPlaying
	}
	st := newLocalizationState(dir)
	for _, raw := range locales {
		loc, err := normalizeEditorLocale(raw)
		if err != nil {
			return err
		}
		if st.hasLocale(loc) {
			return fmt.Errorf("editor: duplicate locale %q", loc)
		}
		st.locales = append(st.locales, loc)
		st.strings[loc] = make(map[string]string)
		st.plurals[loc] = make(map[string]l10n.PluralForms)
	}
	slices.Sort(st.locales)
	e.swapLocalization("New localizations", st)
	e.Status = e.T("l10nPanel.statusOpenedTable")
	e.notify()
	return nil
}

// OpenLocalizations reads all *.yaml string table files in dir with l10n.ParseYAML and opens them in the Localization panel as an undoable command. A missing directory opens an empty workspace targeting dir so saving creates it.
func (e *Editor) OpenLocalizations(dir string) error {
	if e.playing {
		return ErrPlaying
	}
	st := newLocalizationState(dir)
	if dir != "" {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		} else {
			for _, ent := range entries {
				if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".yaml") {
					continue
				}
				full := filepath.Join(dir, ent.Name())
				data, err := os.ReadFile(full)
				if err != nil {
					return err
				}
				tbl, err := l10n.ParseYAML(data)
				if err != nil {
					return loaderr.WithFile(err, full)
				}
				if st.hasLocale(tbl.Locale) {
					return fmt.Errorf("editor: duplicate locale %q in %s", tbl.Locale, full)
				}
				canonical, err := l10n.EncodeYAML(tbl)
				if err != nil {
					return err
				}
				st.locales = append(st.locales, tbl.Locale)
				st.strings[tbl.Locale] = make(map[string]string, len(tbl.Strings))
				st.plurals[tbl.Locale] = make(map[string]l10n.PluralForms, len(tbl.Plurals))
				st.saved[tbl.Locale] = canonical

				for k, v := range tbl.Strings {
					if isPlural, exists := st.keys[k]; exists && isPlural {
						return fmt.Errorf("editor: %s defines key %q as a string, but another locale defines it as plural", full, k)
					}
					st.keys[k] = false
					st.strings[tbl.Locale][k] = v
				}
				for k, forms := range tbl.Plurals {
					if isPlural, exists := st.keys[k]; exists && !isPlural {
						return fmt.Errorf("editor: %s defines key %q as plural, but another locale defines it as a string", full, k)
					}
					st.keys[k] = true
					st.plurals[tbl.Locale][k] = forms
				}
			}
		}
	}
	slices.Sort(st.locales)
	e.swapLocalization("Open localizations", st)
	if dir != "" {
		e.Status = e.T("l10nPanel.statusOpenedDir", l10n.Param("dir", dir))
	} else {
		e.Status = e.T("l10nPanel.statusOpened")
	}
	e.notify()
	return nil
}

// CloseLocalizations closes the Localization panel as an undoable command.
func (e *Editor) CloseLocalizations() error {
	if e.playing {
		return ErrPlaying
	}
	if e.l10n == nil {
		return nil
	}
	e.swapLocalization("Close localizations", nil)
	e.Status = e.T("l10nPanel.statusClosedTable")
	e.notify()
	return nil
}

// LocalizationLocales returns the sorted BCP-47 locale columns of the open localization workspace.
func (e *Editor) LocalizationLocales() []string {
	if e == nil || e.l10n == nil {
		return nil
	}
	return slices.Clone(e.l10n.locales)
}

// LocalizationKeys returns the sorted message key rows of the open localization workspace.
func (e *Editor) LocalizationKeys() []string {
	if e == nil || e.l10n == nil {
		return nil
	}
	out := make([]string, 0, len(e.l10n.keys))
	for k := range e.l10n.keys {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// LocalizationKeyPlural reports whether key is edited as CLDR plural forms.
func (e *Editor) LocalizationKeyPlural(key string) bool {
	if e == nil || e.l10n == nil {
		return false
	}
	return e.l10n.keys[key]
}

// LocalizationValue returns the plain string translation for (locale, key) and whether it is present.
func (e *Editor) LocalizationValue(locale, key string) (string, bool) {
	if e == nil || e.l10n == nil {
		return "", false
	}
	loc := l10n.NormalizeLocale(locale)
	isPlural, ok := e.l10n.keys[key]
	if !ok || isPlural {
		return "", false
	}
	v := e.l10n.strings[loc][key]
	return v, v != ""
}

// LocalizationPlural returns the CLDR plural forms for (locale, key) and whether any form is set.
func (e *Editor) LocalizationPlural(locale, key string) (l10n.PluralForms, bool) {
	if e == nil || e.l10n == nil {
		return l10n.PluralForms{}, false
	}
	loc := l10n.NormalizeLocale(locale)
	isPlural, ok := e.l10n.keys[key]
	if !ok || !isPlural {
		return l10n.PluralForms{}, false
	}
	forms := e.l10n.plurals[loc][key]
	return forms, forms != (l10n.PluralForms{})
}

// LocalizationIsMissing reports whether (locale, key) has a missing translation (an empty string for a simple key, or a missing "other" form for a plural key).
func (e *Editor) LocalizationIsMissing(locale, key string) bool {
	if e == nil || e.l10n == nil {
		return false
	}
	return e.l10n.isMissing(l10n.NormalizeLocale(locale), key)
}

// LocalizationMissing returns every missing (locale, key) translation in deterministic key-then-locale order.
func (e *Editor) LocalizationMissing() []MissingTranslation {
	if e == nil || e.l10n == nil {
		return nil
	}
	keys := e.LocalizationKeys()
	var missing []MissingTranslation
	for _, k := range keys {
		isPlural := e.l10n.keys[k]
		for _, loc := range e.l10n.locales {
			if e.l10n.isMissing(loc, k) {
				missing = append(missing, MissingTranslation{
					Locale: loc,
					Key:    k,
					Plural: isPlural,
				})
			}
		}
	}
	return missing
}

// LocalizationMissingCount returns the number of missing translations across all keys and locales.
func (e *Editor) LocalizationMissingCount() int {
	return len(e.LocalizationMissing())
}

// AddLocalizationLocale adds a normalized BCP-47 locale column to the Localization panel as an undoable command.
func (e *Editor) AddLocalizationLocale(locale string) error {
	if e.playing {
		return ErrPlaying
	}
	if e.l10n == nil {
		return ErrNoLocalization
	}
	loc, err := normalizeEditorLocale(locale)
	if err != nil {
		return err
	}
	if e.l10n.hasLocale(loc) {
		return fmt.Errorf("editor: locale %q already exists", loc)
	}
	next := e.l10n.clone()
	next.locales = append(next.locales, loc)
	slices.Sort(next.locales)
	next.strings[loc] = make(map[string]string)
	next.plurals[loc] = make(map[string]l10n.PluralForms)
	e.swapLocalization("Add locale "+loc, next)
	return nil
}

// RemoveLocalizationLocale removes locale and all its translations from the Localization panel as an undoable command.
func (e *Editor) RemoveLocalizationLocale(locale string) error {
	if e.playing {
		return ErrPlaying
	}
	if e.l10n == nil {
		return ErrNoLocalization
	}
	loc := l10n.NormalizeLocale(locale)
	idx := slices.Index(e.l10n.locales, loc)
	if idx < 0 {
		return fmt.Errorf("editor: locale %q not found", locale)
	}
	next := e.l10n.clone()
	next.locales = slices.Delete(next.locales, idx, idx+1)
	delete(next.strings, loc)
	delete(next.plurals, loc)
	e.swapLocalization("Remove locale "+loc, next)
	return nil
}

// AddLocalizationKey adds a message key row to the Localization panel (plain string when plural is false, CLDR plural forms when true) as an undoable command.
func (e *Editor) AddLocalizationKey(key string, plural bool) error {
	if e.playing {
		return ErrPlaying
	}
	if e.l10n == nil {
		return ErrNoLocalization
	}
	if err := validateLocalizationKey(key); err != nil {
		return err
	}
	if _, exists := e.l10n.keys[key]; exists {
		return fmt.Errorf("editor: localization key %q already exists", key)
	}
	next := e.l10n.clone()
	next.keys[key] = plural
	e.swapLocalization("Add key "+key, next)
	return nil
}

// RemoveLocalizationKey removes key from every locale in the Localization panel as an undoable command.
func (e *Editor) RemoveLocalizationKey(key string) error {
	if e.playing {
		return ErrPlaying
	}
	if e.l10n == nil {
		return ErrNoLocalization
	}
	if _, exists := e.l10n.keys[key]; !exists {
		return fmt.Errorf("editor: localization key %q not found", key)
	}
	next := e.l10n.clone()
	delete(next.keys, key)
	for _, m := range next.strings {
		delete(m, key)
	}
	for _, m := range next.plurals {
		delete(m, key)
	}
	e.swapLocalization("Remove key "+key, next)
	return nil
}

// SetLocalizationKeyPlural switches key between plain string mode and CLDR plural mode as an undoable command, preserving text in the "other" plural form (and vice versa).
func (e *Editor) SetLocalizationKeyPlural(key string, plural bool) error {
	if e.playing {
		return ErrPlaying
	}
	if e.l10n == nil {
		return ErrNoLocalization
	}
	cur, exists := e.l10n.keys[key]
	if !exists {
		return fmt.Errorf("editor: localization key %q not found", key)
	}
	if cur == plural {
		return nil
	}
	next := e.l10n.clone()
	next.keys[key] = plural
	for _, loc := range next.locales {
		if plural {
			if txt := next.strings[loc][key]; txt != "" {
				if next.plurals[loc] == nil {
					next.plurals[loc] = make(map[string]l10n.PluralForms)
				}
				next.plurals[loc][key] = l10n.PluralForms{Other: txt}
			}
			delete(next.strings[loc], key)
		} else {
			forms := next.plurals[loc][key]
			txt := forms.Other
			if txt == "" {
				txt = forms.One
			}
			if txt != "" {
				if next.strings[loc] == nil {
					next.strings[loc] = make(map[string]string)
				}
				next.strings[loc][key] = txt
			}
			delete(next.plurals[loc], key)
		}
	}
	e.swapLocalization("Toggle plural "+key, next)
	return nil
}

// SetLocalizationString sets the localized string for (locale, key) as an undoable command. Setting an empty string clears the translation so it is flagged as missing and omitted on save (allowing runtime fallback).
func (e *Editor) SetLocalizationString(locale, key, value string) error {
	if e.playing {
		return ErrPlaying
	}
	if e.l10n == nil {
		return ErrNoLocalization
	}
	loc := l10n.NormalizeLocale(locale)
	if !e.l10n.hasLocale(loc) {
		return fmt.Errorf("editor: locale %q not found", locale)
	}
	isPlural, exists := e.l10n.keys[key]
	if !exists {
		return fmt.Errorf("editor: localization key %q not found", key)
	}
	if isPlural {
		return fmt.Errorf("editor: localization key %q is plural; use SetLocalizationPlural", key)
	}
	if e.l10n.strings[loc][key] == value {
		return nil
	}
	next := e.l10n.clone()
	if next.strings[loc] == nil {
		next.strings[loc] = make(map[string]string)
	}
	if value == "" {
		delete(next.strings[loc], key)
	} else {
		next.strings[loc][key] = value
	}
	e.swapLocalization("Edit "+key+" ("+loc+")", next)
	return nil
}

// SetLocalizationPlural sets the CLDR plural forms for (locale, key) as an undoable command. Setting an empty PluralForms clears the translation so it is flagged as missing and omitted on save.
func (e *Editor) SetLocalizationPlural(locale, key string, forms l10n.PluralForms) error {
	if e.playing {
		return ErrPlaying
	}
	if e.l10n == nil {
		return ErrNoLocalization
	}
	loc := l10n.NormalizeLocale(locale)
	if !e.l10n.hasLocale(loc) {
		return fmt.Errorf("editor: locale %q not found", locale)
	}
	isPlural, exists := e.l10n.keys[key]
	if !exists {
		return fmt.Errorf("editor: localization key %q not found", key)
	}
	if !isPlural {
		return fmt.Errorf("editor: localization key %q is not plural; use SetLocalizationString", key)
	}
	if e.l10n.plurals[loc][key] == forms {
		return nil
	}
	next := e.l10n.clone()
	if next.plurals[loc] == nil {
		next.plurals[loc] = make(map[string]l10n.PluralForms)
	}
	if forms == (l10n.PluralForms{}) {
		delete(next.plurals[loc], key)
	} else {
		next.plurals[loc][key] = forms
	}
	e.swapLocalization("Edit plural "+key+" ("+loc+")", next)
	return nil
}

// SetLocalizationPluralForm sets one CLDR plural category ("zero", "one", "two", "few", "many", or "other") of (locale, key) as an undoable command.
func (e *Editor) SetLocalizationPluralForm(locale, key, category, value string) error {
	if e.playing {
		return ErrPlaying
	}
	if e.l10n == nil {
		return ErrNoLocalization
	}
	loc := l10n.NormalizeLocale(locale)
	if !e.l10n.hasLocale(loc) {
		return fmt.Errorf("editor: locale %q not found", locale)
	}
	isPlural, exists := e.l10n.keys[key]
	if !exists {
		return fmt.Errorf("editor: localization key %q not found", key)
	}
	if !isPlural {
		return fmt.Errorf("editor: localization key %q is not plural", key)
	}
	forms := e.l10n.plurals[loc][key]
	switch category {
	case "zero":
		forms.Zero = value
	case "one":
		forms.One = value
	case "two":
		forms.Two = value
	case "few":
		forms.Few = value
	case "many":
		forms.Many = value
	case "other":
		forms.Other = value
	default:
		return fmt.Errorf("editor: unknown CLDR plural category %q", category)
	}
	return e.SetLocalizationPlural(loc, key, forms)
}

// LocalizationTable returns the canonical l10n.StringTable snapshot for locale.
func (e *Editor) LocalizationTable(locale string) (*l10n.StringTable, error) {
	if e == nil || e.l10n == nil {
		return nil, ErrNoLocalization
	}
	loc := l10n.NormalizeLocale(locale)
	if !e.l10n.hasLocale(loc) {
		return nil, fmt.Errorf("editor: locale %q not found", locale)
	}
	return e.l10n.tableFor(loc), nil
}

// SaveLocalizationYAML encodes locale's string table as deterministic canonical YAML.
func (e *Editor) SaveLocalizationYAML(locale string) ([]byte, error) {
	t, err := e.LocalizationTable(locale)
	if err != nil {
		return nil, err
	}
	return l10n.EncodeYAML(t)
}

// LocalizationDirty reports whether any locale table in the open workspace differs from what was opened or last saved.
func (e *Editor) LocalizationDirty() bool {
	if e == nil || e.l10n == nil {
		return false
	}
	if len(e.l10n.locales) != len(e.l10n.saved) {
		return true
	}
	for _, loc := range e.l10n.locales {
		prev, ok := e.l10n.saved[loc]
		if !ok {
			return true
		}
		cur, err := l10n.EncodeYAML(e.l10n.tableFor(loc))
		if err != nil || !bytes.Equal(cur, prev) {
			return true
		}
	}
	return false
}

// SaveLocalizations writes each locale's canonical YAML file to <LocalizationDir>/<locale>.yaml and removes files for locales that were loaded from disk and subsequently removed.
func (e *Editor) SaveLocalizations() error {
	if e == nil || e.l10n == nil {
		return ErrNoLocalization
	}
	return e.SaveLocalizationsTo(e.l10n.dir)
}

// SaveLocalizationsTo writes each locale's canonical YAML file to <dir>/<locale>.yaml and sets dir as the workspace's localization directory.
func (e *Editor) SaveLocalizationsTo(dir string) error {
	if e == nil || e.l10n == nil {
		return ErrNoLocalization
	}
	if dir == "" {
		return errors.New("editor: no localization directory set")
	}
	encoded := make(map[string][]byte, len(e.l10n.locales))
	for _, loc := range e.l10n.locales {
		data, err := l10n.EncodeYAML(e.l10n.tableFor(loc))
		if err != nil {
			return fmt.Errorf("editor: encode locale %q: %w", loc, err)
		}
		encoded[loc] = data
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, loc := range e.l10n.locales {
		target := filepath.Join(dir, loc+".yaml")
		if err := writeFileAtomic(target, encoded[loc]); err != nil {
			return err
		}
	}
	// Remove files for locales that previously existed in dir and were removed.
	if dir == e.l10n.dir {
		for oldLoc := range e.l10n.saved {
			if !e.l10n.hasLocale(oldLoc) {
				if err := os.Remove(filepath.Join(dir, oldLoc+".yaml")); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
		}
	}
	e.l10n.dir = dir
	e.l10n.saved = encoded
	e.l10n.lastErr = nil
	e.filesRev++
	e.invalidateProjectIndex()
	e.Status = e.T("l10nPanel.statusSaved", l10n.Param("count", len(e.l10n.locales)), l10n.Param("dir", dir))
	e.notify()
	return nil
}

// maxLocalizationImportBytes caps CSV/PO files loaded in the editor Localization panel.
const maxLocalizationImportBytes = 64 << 20

func (e *Editor) localizationSourceLocale() string {
	if e == nil || e.l10n == nil || len(e.l10n.locales) == 0 {
		return ""
	}
	if e.l10n.hasLocale("en") {
		return "en"
	}
	return e.l10n.locales[0]
}

func (e *Editor) orderedLocalizationTables() []*l10n.StringTable {
	if e == nil || e.l10n == nil || len(e.l10n.locales) == 0 {
		return nil
	}
	src := e.localizationSourceLocale()
	tables := make([]*l10n.StringTable, 0, len(e.l10n.locales))
	if src != "" {
		tables = append(tables, e.l10n.tableFor(src))
	}
	for _, loc := range e.l10n.locales {
		if loc == src {
			continue
		}
		tables = append(tables, e.l10n.tableFor(loc))
	}
	return tables
}

// ExportLocalizationCSV writes all open locale string tables to w as deterministic CSV (including CLDR plurals when present).
func (e *Editor) ExportLocalizationCSV(w io.Writer) error {
	if e == nil || e.l10n == nil {
		return ErrNoLocalization
	}
	tables := e.orderedLocalizationTables()
	if len(tables) == 0 {
		return errors.New("editor: no locales to export")
	}
	return l10n.ExportTablesCSV(w, tables, l10n.CSVOptions{})
}

// ExportLocalizationCSVFile writes all open locale string tables to path as deterministic CSV.
func (e *Editor) ExportLocalizationCSVFile(path string) error {
	var buf bytes.Buffer
	if err := e.ExportLocalizationCSV(&buf); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := writeFileAtomic(path, buf.Bytes()); err != nil {
		return err
	}
	e.Status = e.T("l10nPanel.statusExported", l10n.Param("path", path))
	e.notify()
	return nil
}

// ExportLocalizationPO writes locale's string table to w as a deterministic GNU gettext .po file, using the workspace's source locale ("en" or first locale) for msgid source text.
func (e *Editor) ExportLocalizationPO(w io.Writer, locale string) error {
	if e == nil || e.l10n == nil {
		return ErrNoLocalization
	}
	loc := l10n.NormalizeLocale(locale)
	if !e.l10n.hasLocale(loc) {
		return fmt.Errorf("editor: locale %q not found", locale)
	}
	var src *l10n.StringTable
	if srcLoc := e.localizationSourceLocale(); srcLoc != "" {
		src = e.l10n.tableFor(srcLoc)
	}
	return l10n.ExportPO(w, src, e.l10n.tableFor(loc), l10n.POOptions{})
}

// ExportLocalizationPOFile writes locale's string table to path as a deterministic GNU gettext .po file.
func (e *Editor) ExportLocalizationPOFile(path, locale string) error {
	var buf bytes.Buffer
	if err := e.ExportLocalizationPO(&buf, locale); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := writeFileAtomic(path, buf.Bytes()); err != nil {
		return err
	}
	e.Status = e.T("l10nPanel.statusExported", l10n.Param("path", path))
	e.notify()
	return nil
}

// LocalizationImportPreview returns the staged import preview (if any) waiting to be applied or cancelled in the Localization panel.
func (e *Editor) LocalizationImportPreview() *LocalizationImportPreview {
	if e == nil || e.l10n == nil {
		return nil
	}
	return e.l10n.pendingImport
}

// PreviewLocalizationImport parses CSV or gettext PO bytes, refuses unknown locales and placeholder mismatches against the source locale, and stages a cell-by-cell preview without modifying the open tables or undo history until ApplyLocalizationImport is called.
func (e *Editor) PreviewLocalizationImport(format string, data []byte, sourcePath string) (*LocalizationImportPreview, error) {
	if e == nil || e.l10n == nil {
		return nil, ErrNoLocalization
	}
	if e.playing {
		return nil, ErrPlaying
	}
	fmtName := strings.ToLower(strings.TrimSpace(format))
	if fmtName == "" {
		switch strings.ToLower(filepath.Ext(sourcePath)) {
		case ".csv":
			fmtName = "csv"
		case ".po":
			fmtName = "po"
		default:
			return nil, fmt.Errorf("editor: cannot detect localization import format from %q (want .csv or .po)", sourcePath)
		}
	}

	incoming := make(map[string]*l10n.StringTable)
	var locales []string
	var fuzzy []string

	switch fmtName {
	case "csv":
		res, err := l10n.ImportTablesCSV(bytes.NewReader(data), l10n.CSVOptions{})
		if err != nil {
			return nil, err
		}
		for _, loc := range res.Locales {
			if !e.l10n.hasLocale(loc) {
				return nil, fmt.Errorf("editor: unknown locale %q in import (open locales: %s)", loc, strings.Join(e.l10n.locales, ", "))
			}
			incoming[loc] = res.Tables[loc]
			locales = append(locales, loc)
		}
	case "po":
		res, err := l10n.ImportPO(bytes.NewReader(data), "")
		if err != nil {
			return nil, err
		}
		if !e.l10n.hasLocale(res.Locale) {
			return nil, fmt.Errorf("editor: unknown locale %q in import (open locales: %s)", res.Locale, strings.Join(e.l10n.locales, ", "))
		}
		incoming[res.Locale] = res.Table
		locales = []string{res.Locale}
		fuzzy = res.Fuzzy
	default:
		return nil, fmt.Errorf("editor: unsupported localization import format %q (want csv or po)", fmtName)
	}

	mergedTables := make(map[string]*l10n.StringTable, len(incoming))
	for _, loc := range locales {
		m, err := l10n.MergeStringTable(e.l10n.tableFor(loc), incoming[loc])
		if err != nil {
			return nil, err
		}
		mergedTables[loc] = m
	}

	srcLoc := e.localizationSourceLocale()
	var srcTable *l10n.StringTable
	if m, ok := mergedTables[srcLoc]; ok {
		srcTable = m
	} else if srcLoc != "" {
		srcTable = e.l10n.tableFor(srcLoc)
	}
	for _, loc := range locales {
		if srcTable != nil && loc != srcTable.Locale {
			if err := l10n.ValidateTablePlaceholders(srcTable, mergedTables[loc]); err != nil {
				return nil, err
			}
		}
	}

	next := e.l10n.clone()
	next.pendingImport = nil
	var changes []LocalizationImportChange

	for _, loc := range locales {
		m := mergedTables[loc]
		if next.strings[loc] == nil {
			next.strings[loc] = make(map[string]string)
		}
		if next.plurals[loc] == nil {
			next.plurals[loc] = make(map[string]l10n.PluralForms)
		}
		for k, after := range m.Strings {
			if isPlural, exists := next.keys[k]; exists && isPlural {
				return nil, fmt.Errorf("editor: locale %q key %q is a string in import, but plural in workspace", loc, k)
			}
			before := e.l10n.strings[loc][k]
			next.keys[k] = false
			next.strings[loc][k] = after
			if before != after {
				kind := LocalizationImportUpdate
				if before == "" {
					kind = LocalizationImportAdd
				}
				changes = append(changes, LocalizationImportChange{
					Locale: loc,
					Key:    k,
					Before: before,
					After:  after,
					Kind:   kind,
				})
			}
		}
		for k, afterForms := range m.Plurals {
			if isPlural, exists := next.keys[k]; exists && !isPlural {
				return nil, fmt.Errorf("editor: locale %q key %q is plural in import, but a string in workspace", loc, k)
			}
			beforeForms := e.l10n.plurals[loc][k]
			next.keys[k] = true
			next.plurals[loc][k] = afterForms
			for _, cat := range pluralCategories {
				before := pluralFormField(beforeForms, cat)
				after := pluralFormField(afterForms, cat)
				if before != after {
					kind := LocalizationImportUpdate
					if before == "" {
						kind = LocalizationImportAdd
					}
					changes = append(changes, LocalizationImportChange{
						Locale:         loc,
						Key:            k,
						PluralCategory: cat,
						Before:         before,
						After:          after,
						Kind:           kind,
					})
				}
			}
		}
	}

	slices.SortFunc(changes, func(a, b LocalizationImportChange) int {
		return cmp.Or(
			cmp.Compare(a.Key, b.Key),
			cmp.Compare(pluralCategoryRank(a.PluralCategory), pluralCategoryRank(b.PluralCategory)),
			cmp.Compare(a.Locale, b.Locale),
		)
	})

	preview := &LocalizationImportPreview{
		SourcePath: sourcePath,
		Format:     fmtName,
		Locales:    locales,
		Changes:    changes,
		Fuzzy:      fuzzy,
		next:       next,
	}
	e.l10n.pendingImport = preview
	e.l10n.lastErr = nil
	e.notify()
	return preview, nil
}

func pluralCategoryRank(cat string) int {
	if cat == "" {
		return -1
	}
	if idx := slices.Index(pluralCategories, cat); idx >= 0 {
		return idx
	}
	return len(pluralCategories)
}

// PreviewLocalizationImportFile reads a .csv or .po file from disk (bounded to 64 MiB) and stages an import preview in the Localization panel.
func (e *Editor) PreviewLocalizationImportFile(path string) (*LocalizationImportPreview, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxLocalizationImportBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxLocalizationImportBytes {
		return nil, fmt.Errorf("editor: localization import file %s exceeds %d byte limit", path, maxLocalizationImportBytes)
	}
	return e.PreviewLocalizationImport("", data, path)
}

// ApplyLocalizationImport commits the staged LocalizationImportPreview to the open workspace as a single undoable step.
func (e *Editor) ApplyLocalizationImport() error {
	if e == nil || e.l10n == nil {
		return ErrNoLocalization
	}
	if e.playing {
		return ErrPlaying
	}
	prev := e.l10n.pendingImport
	if prev == nil {
		return errors.New("editor: no pending localization import preview")
	}
	if len(prev.Changes) == 0 {
		e.l10n.pendingImport = nil
		e.notify()
		return nil
	}
	next := prev.next.clone()
	next.dir = e.l10n.dir
	next.saved = make(map[string][]byte, len(e.l10n.saved))
	for loc, raw := range e.l10n.saved {
		next.saved[loc] = bytes.Clone(raw)
	}
	next.previewOpen = e.l10n.previewOpen
	next.previewArgs = e.l10n.previewArgs
	e.l10n.pendingImport = nil
	e.swapLocalization("Import translations", next)
	e.Status = e.T("l10nPanel.statusImported", l10n.Param("count", len(prev.Changes)))
	e.notify()
	return nil
}

// CancelLocalizationImport discards any staged import preview without modifying translations or undo history.
func (e *Editor) CancelLocalizationImport() {
	if e == nil || e.l10n == nil || e.l10n.pendingImport == nil {
		return
	}
	e.l10n.pendingImport = nil
	e.notify()
}

// TriggerLocalizationImport calls OnLocalizationImport when set, or opens the native file picker for .csv / .po files and stages a changed-cells preview.
func (e *Editor) TriggerLocalizationImport() {
	if e == nil || e.playing || e.l10n == nil {
		return
	}
	if e.OnLocalizationImport != nil {
		e.OnLocalizationImport()
		return
	}
	if e.scope != nil && !e.scope.Disposed() {
		e.scope.PickFiles(core.PickFilesOptions{
			Title:    e.T("l10nPanel.importPickTitle"),
			Multiple: false,
		}, func(files []core.File, err error) {
			if err != nil {
				e.reportLocalizationError(err)
				return
			}
			if len(files) == 0 || files[0].Path == "" {
				return
			}
			if _, perr := e.PreviewLocalizationImportFile(files[0].Path); perr != nil {
				e.reportLocalizationError(perr)
			}
		})
	}
}

// TriggerLocalizationExport calls OnLocalizationExport when set, or encodes the open tables as CSV and opens the native save dialog.
func (e *Editor) TriggerLocalizationExport() {
	if e == nil || e.playing || e.l10n == nil {
		return
	}
	if e.OnLocalizationExport != nil {
		e.OnLocalizationExport()
		return
	}
	var buf bytes.Buffer
	if err := e.ExportLocalizationCSV(&buf); err != nil {
		e.reportLocalizationError(err)
		return
	}
	if e.scope != nil && !e.scope.Disposed() {
		e.scope.SaveFile(core.SaveOptions{
			Name: "strings.csv",
			MIME: "text/csv",
			Data: buf.Bytes(),
		}, func(saved bool, path string, err error) {
			if err != nil {
				e.reportLocalizationError(err)
				return
			}
			if !saved {
				return
			}
			e.Status = e.T("l10nPanel.statusExported", l10n.Param("path", path))
			e.notify()
		})
	}
}

func normalizeEditorLocale(raw string) (string, error) {
	loc := l10n.NormalizeLocale(raw)
	if loc == "" {
		return "", fmt.Errorf("editor: empty locale %q", raw)
	}
	for sub := range strings.SplitSeq(loc, "-") {
		if len(sub) == 0 || len(sub) > 8 {
			return "", fmt.Errorf("editor: locale %q is not a valid BCP-47 tag", raw)
		}
		for i := range len(sub) {
			c := sub[i]
			if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9') {
				return "", fmt.Errorf("editor: locale %q is not a valid BCP-47 tag", raw)
			}
		}
	}
	return loc, nil
}

func validateLocalizationKey(key string) error {
	if key == "" {
		return errors.New("editor: localization key must not be empty")
	}
	if strings.TrimSpace(key) != key {
		return fmt.Errorf("editor: localization key %q must not have surrounding spaces", key)
	}
	if strings.IndexFunc(key, unicode.IsControl) >= 0 {
		return fmt.Errorf("editor: localization key %q must not contain control characters", key)
	}
	return nil
}

// LocalizationPanelView renders the Localization table editor below the viewport while a localization workspace is open: keys as rows, project locales as columns, missing translation highlights, CLDR plural form editors, adding/removing keys and locales, and saving each locale's YAML file.
func LocalizationPanelView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	return core.Show{
		When: func() bool {
			_ = rev.Get()
			return ed.LocalizationOpen()
		},
		Then: func(cx *core.Scope) core.Node { return localizationPanel(cx, ed, rev) },
	}
}

func localizationPanel(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	p := ed.Palette(cx)
	newKey := core.NewSignal(cx, "")
	newKeyPlural := core.NewSignal(cx, false)
	newLocale := core.NewSignal(cx, "")
	saveShortcut := FormatShortcut(ed.EffectiveShortcut(CmdSave), cx.Env().OS())

	disabled := func() bool {
		_ = rev.Get()
		return ed.Playing()
	}

	// structure changes when locales, keys, loading state, theme appearance, or key plural modes change, so the table remounts then and not on every keystroke inside a translation input.
	structure := core.NewMemo(cx, func() string {
		_ = rev.Get()
		if !ed.LocalizationOpen() {
			return ""
		}
		var b strings.Builder
		if cx.Dark() {
			b.WriteString("D|")
		} else {
			b.WriteString("L|")
		}
		if ed.LocalizationLoading() {
			b.WriteString("loading|")
		}
		b.WriteString("L:")
		for _, loc := range ed.LocalizationLocales() {
			b.WriteString(loc)
			b.WriteByte(',')
		}
		b.WriteString("|K:")
		for _, k := range ed.LocalizationKeys() {
			b.WriteString(k)
			if ed.LocalizationKeyPlural(k) {
				b.WriteString(":p")
			} else {
				b.WriteString(":s")
			}
			b.WriteByte(',')
		}
		return b.String()
	})

	// Memoize missing-presence so unrelated rev ticks do not remount the status pill icon.
	hasMissing := core.NewMemo(cx, func() bool {
		_ = rev.Get()
		return ed.LocalizationMissingCount() > 0
	})

	missingPill := core.View{
		StyleFunc: func() core.Style {
			bg := p.Added.Fill
			border := p.Added.Edge
			if hasMissing.Get() {
				bg = p.Warning.Fill
				border = p.Warning.Edge
			}
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          specSpace4,
				Height:       core.Pt(24),
				Padding:      core.Symmetric(0, specSpace8),
				CornerRadius: specRadiusControl,
				Background:   bg,
				BorderWidth:  1,
				BorderColor:  border,
				FlexShrink:   core.NoShrink,
			}
		},
		Children: []core.Node{
			specDynamicIcon(
				func() *core.SVG {
					if hasMissing.Get() {
						return lucide.TriangleAlert()
					}
					return lucide.CircleCheck()
				},
				13,
				func() core.Color {
					if hasMissing.Get() {
						return p.Warning.Fg
					}
					return p.Added.Fg
				},
			),
			core.Text{
				TestID: "l10n-missing-count",
				ContentFunc: func() string {
					_ = rev.Get()
					return ed.Plural("l10nPanel.missingCount", ed.LocalizationMissingCount())
				},
				StyleFunc: func() core.Style {
					col := p.Added.Fg
					if hasMissing.Get() {
						col = p.Warning.Fg
					}
					return core.Style{FontSize: 11.5, FontWeight: core.FontWeightSemibold, Color: col}
				},
			},
		},
	}

	header := specPanelHeader(p,
		specPanelTitle(p, "", lucide.Languages, ed.T("l10nPanel.title"), nil),
		missingPill,
		core.View{
			Style: core.Style{Width: core.Pt(144)},
			Children: []core.Node{ui.Input{
				TestID:      "l10n-add-key-input",
				Label:       ed.T("l10nPanel.newKeyLabel"),
				Placeholder: ed.T("l10nPanel.newKeyPlaceholder"),
				Style:       specInputStyle(p),
				Disabled:    disabled,
				Value:       newKey.Get,
				OnChange:    newKey.Set,
			}},
		},
		specPanelToggle(p, specPanelToggleSpec{
			TestID:   "l10n-add-key-plural",
			Text:     ed.T("l10nPanel.plural"),
			Label:    ed.T("l10nPanel.pluralLabel"),
			Tooltip:  ed.T("l10nPanel.pluralTooltip"),
			Disabled: disabled,
			On:       newKeyPlural.Get,
			OnChange: newKeyPlural.Set,
		}),
		specPanelButton(p, specPanelButtonSpec{
			TestID:  "l10n-add-key",
			Text:    ed.T("l10nPanel.addKey"),
			Icon:    lucide.Plus,
			Label:   ed.T("l10nPanel.addKey"),
			Tooltip: ed.T("l10nPanel.addKeyTooltip"),
			Variant: specBtnSecondary,
			Compact: true,
			Disabled: func() bool {
				return disabled() || strings.TrimSpace(newKey.Get()) == ""
			},
			OnPress: func() {
				if err := ed.AddLocalizationKey(newKey.Get(), newKeyPlural.Get()); err != nil {
					ed.reportLocalizationError(err)
					return
				}
				newKey.Set("")
				newKeyPlural.Set(false)
			},
		}),
		core.View{
			Style: core.Style{Width: core.Pt(88)},
			Children: []core.Node{ui.Input{
				TestID:      "l10n-add-locale-input",
				Label:       ed.T("l10nPanel.newLocaleLabel"),
				Placeholder: "ja",
				Style:       specInputStyle(p),
				Disabled:    disabled,
				Value:       newLocale.Get,
				OnChange:    newLocale.Set,
			}},
		},
		specPanelButton(p, specPanelButtonSpec{
			TestID:  "l10n-add-locale",
			Text:    ed.T("l10nPanel.addLocale"),
			Icon:    lucide.Globe,
			Label:   ed.T("l10nPanel.addLocale"),
			Tooltip: ed.T("l10nPanel.addLocaleTooltip"),
			Variant: specBtnSecondary,
			Compact: true,
			Disabled: func() bool {
				return disabled() || strings.TrimSpace(newLocale.Get()) == ""
			},
			OnPress: func() {
				if err := ed.AddLocalizationLocale(newLocale.Get()); err != nil {
					ed.reportLocalizationError(err)
					return
				}
				newLocale.Set("")
			},
		}),
		specPanelToggle(p, specPanelToggleSpec{
			TestID:  "l10n-preview-toggle",
			Text:    ed.T("l10nPanel.preview"),
			Label:   ed.T("l10nPanel.previewLabel"),
			Tooltip: ed.T("l10nPanel.previewTooltip"),
			On: func() bool {
				_ = rev.Get()
				return ed.LocalizationPreviewOpen()
			},
			OnChange: ed.SetLocalizationPreviewOpen,
		}),
		core.View{Style: core.Style{FlexGrow: 1}},
		specPanelButton(p, specPanelButtonSpec{
			TestID:   "l10n-import",
			Text:     ed.T("l10nPanel.import"),
			Icon:     lucide.Upload,
			Label:    ed.T("l10nPanel.import"),
			Tooltip:  ed.T("l10nPanel.importTooltip"),
			Variant:  specBtnSecondary,
			Compact:  true,
			Disabled: disabled,
			OnPress:  ed.TriggerLocalizationImport,
		}),
		specPanelButton(p, specPanelButtonSpec{
			TestID:   "l10n-export",
			Text:     ed.T("l10nPanel.export"),
			Icon:     lucide.Download,
			Label:    ed.T("l10nPanel.export"),
			Tooltip:  ed.T("l10nPanel.exportTooltip"),
			Variant:  specBtnSecondary,
			Compact:  true,
			Disabled: disabled,
			OnPress:  ed.TriggerLocalizationExport,
		}),
		specPanelButton(p, specPanelButtonSpec{
			TestID:   "l10n-save",
			Text:     ed.T("l10nPanel.saveStrings"),
			Icon:     lucide.Save,
			Label:    ed.T("l10nPanel.saveStrings"),
			Tooltip:  specShortcutTip(ed.T("l10nPanel.saveStrings"), saveShortcut),
			Variant:  specBtnQuiet,
			Compact:  true,
			Disabled: disabled,
			OnPress:  func() { ed.reportLocalizationError(ed.SaveLocalizations()) },
		}),
		specPanelButton(p, specPanelButtonSpec{
			TestID:   "l10n-close",
			Icon:     lucide.X,
			Label:    ed.T("l10nPanel.closeLabel"),
			Tooltip:  specShortcutTip(ed.T("l10nPanel.closeLabel"), "Esc"),
			Variant:  specBtnGhost,
			Compact:  true,
			Disabled: disabled,
			OnPress:  func() { ed.reportLocalizationError(ed.CloseLocalizations()) },
		}),
	)

	errorBanner := core.Show{
		When: func() bool {
			_ = rev.Get()
			return ed.LocalizationError() != nil
		},
		Then: func(cx *core.Scope) core.Node {
			p := ed.Palette(cx)
			dismissBtn := specPanelButton(p, specPanelButtonSpec{
				TestID:  "l10n-error-dismiss",
				Icon:    lucide.X,
				Label:   ed.T("l10nPanel.dismissErrorLabel"),
				Tooltip: ed.T("l10nPanel.dismissErrorTooltip"),
				Variant: specBtnGhost,
				Compact: true,
				OnPress: ed.ClearLocalizationError,
			})
			return core.View{
				Style: core.Style{Padding: core.Edges{Top: specSpace8, Left: specSpace16, Right: specSpace16}, FlexShrink: core.NoShrink},
				Children: []core.Node{
					specStatusBanner(p, "l10n-error", false, "", func() string {
						_ = rev.Get()
						if err := ed.LocalizationError(); err != nil {
							return err.Error()
						}
						return ""
					}, dismissBtn),
				},
			}
		},
	}

	previewBar := core.Show{
		When: func() bool {
			_ = rev.Get()
			return ed.LocalizationPreviewOpen()
		},
		Then: func(cx *core.Scope) core.Node {
			p := ed.Palette(cx)
			return core.View{
				TestID: "l10n-preview-bar",
				Style: core.Style{
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Gap:         specSpace8,
					Padding:     core.Symmetric(specSpace4, specSpace16),
					Borders:     core.Edges{Bottom: 1},
					BorderColor: p.Line,
					FlexShrink:  core.NoShrink,
				},
				Children: []core.Node{
					specIcon(lucide.Eye, 13, p.TextFaint),
					specSectionLabel(p, ed.T("l10nPanel.previewArgsLabel")),
					core.View{
						Style: core.Style{FlexGrow: 1},
						Children: []core.Node{ui.Input{
							TestID:      "l10n-preview-args",
							Label:       ed.T("l10nPanel.previewArgsLabel"),
							Placeholder: ed.T("l10nPanel.previewArgsPlaceholder"),
							Style:       specInputStyle(p),
							Value: func() string {
								_ = rev.Get()
								return ed.LocalizationPreviewArgs()
							},
							OnChange: ed.SetLocalizationPreviewArgs,
						}},
					},
				},
			}
		},
	}

	table := ui.ScrollView{
		Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
		ContentStyle: core.Style{
			Padding: core.Symmetric(specSpace8, specSpace16),
			Gap:     specSpace8,
		},
		Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			if structure.Get() == "" {
				return nil
			}
			p := ed.Palette(cx)
			if ed.LocalizationLoading() {
				return specLoadingState(p, "l10n-loading", ed.T("l10nPanel.loading"))
			}
			locales := ed.LocalizationLocales()
			keys := ed.LocalizationKeys()
			if len(locales) == 0 && len(keys) == 0 {
				return specEmptyState(p, "l10n-empty", lucide.Languages, p.TextFaint, ed.T("l10nPanel.emptyTitle"), ed.T("l10nPanel.emptyDesc"), nil)
			}

			// Column headers: Key + one column per locale.
			colHeaders := make([]core.Node, 0, len(locales)+1)
			colHeaders = append(colHeaders, core.View{
				Style: core.Style{Width: core.Pt(188), Padding: core.Symmetric(0, specSpace4)},
				Children: []core.Node{
					specSectionLabel(p, ed.T("l10nPanel.colKey")),
				},
			})
			for _, locale := range locales {
				loc := locale
				colHeaders = append(colHeaders, core.View{
					TestID: "l10n-col-" + loc,
					Style: core.Style{
						FlexGrow:       1,
						FlexBasis:      core.Pt(188),
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Symmetric(0, specSpace8),
						Gap:            specSpace8,
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: specSpace4},
							Children: []core.Node{
								specIcon(lucide.Globe, 13, p.TextFaint),
								core.Text{
									Content: loc,
									Style: core.Style{
										FontFamily: core.FontMonospace,
										FontSize:   11.5,
										FontWeight: core.FontWeightSemibold,
										Color:      p.TextPrimary,
									},
								},
							},
						},
						specPanelButton(p, specPanelButtonSpec{
							TestID:     "l10n-remove-locale-" + loc,
							Icon:       lucide.X,
							Label:      ed.T("l10nPanel.removeLocaleLabel", l10n.Param("locale", loc)),
							Tooltip:    ed.T("l10nPanel.removeLocaleLabel", l10n.Param("locale", loc)),
							Variant:    specBtnGhost,
							Compact:    true,
							InsetFocus: true,
							Disabled:   disabled,
							OnPress:    func() { ed.reportLocalizationError(ed.RemoveLocalizationLocale(loc)) },
						}),
					},
				})
			}

			rows := make([]core.Node, 0, len(keys)+2)
			rows = append(rows, core.View{
				Style: core.Style{
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Gap:         specSpace8,
					Borders:     core.Edges{Bottom: 1},
					BorderColor: p.Line,
					Padding:     core.Edges{Bottom: specSpace4},
				},
				Children: colHeaders,
			})

			if len(keys) == 0 {
				rows = append(rows, specEmptyState(p, "l10n-empty", lucide.Languages, p.TextFaint, ed.T("l10nPanel.emptyKeysTitle"), ed.T("l10nPanel.emptyKeysDesc"), nil))
				return core.View{Style: core.Style{Gap: specSpace8}, Children: rows}
			}

			for _, keyName := range keys {
				k := keyName
				isPlural := ed.LocalizationKeyPlural(k)
				cells := make([]core.Node, 0, len(locales)+1)

				keyLabelNodes := []core.Node{
					core.Text{
						Content: k,
						Style: core.Style{
							FontFamily: core.FontMonospace,
							FontSize:   11.5,
							FontWeight: core.FontWeightSemibold,
							Color:      p.TextPrimary,
						},
					},
				}
				if isPlural {
					keyLabelNodes = append(keyLabelNodes, core.View{
						Style: core.Style{
							Height:         core.Pt(20),
							Padding:        core.Symmetric(0, specSpace8),
							CornerRadius:   specRadiusControl,
							Background:     p.Raised,
							BorderWidth:    1,
							BorderColor:    p.LineRaised,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						},
						Children: []core.Node{
							core.Text{
								Content: ed.T("l10nPanel.pluralBadge"),
								Style: core.Style{
									FontSize:   11,
									FontWeight: core.FontWeightSemibold,
									Color:      p.TextFaint,
								},
							},
						},
					})
				}
				cells = append(cells, core.View{
					Style: core.Style{
						Width:      core.Pt(188),
						Padding:    core.Symmetric(specSpace4, specSpace4),
						Gap:        specSpace8,
						AlignItems: core.AlignStart,
					},
					Children: []core.Node{
						core.View{
							Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: specSpace8, Wrap: core.Wrap},
							Children: keyLabelNodes,
						},
						specPanelButton(p, specPanelButtonSpec{
							TestID:     "l10n-remove-key-" + k,
							Text:       ed.T("l10nPanel.remove"),
							Icon:       lucide.Trash,
							Label:      ed.T("l10nPanel.removeKeyLabel", l10n.Param("key", k)),
							Tooltip:    ed.T("l10nPanel.removeKeyLabel", l10n.Param("key", k)),
							Variant:    specBtnGhost,
							Compact:    true,
							InsetFocus: true,
							Disabled:   disabled,
							OnPress:    func() { ed.reportLocalizationError(ed.RemoveLocalizationKey(k)) },
						}),
					},
				})

				for _, locale := range locales {
					loc := locale
					cells = append(cells, localizationCell(cx, p, ed, rev, loc, k, isPlural, disabled))
				}

				rows = append(rows, core.View{
					TestID: "l10n-row-" + k,
					Style: core.Style{
						Direction:   core.Row,
						AlignItems:  core.AlignStart,
						Gap:         specSpace8,
						Padding:     core.Symmetric(specSpace8, 0),
						Borders:     core.Edges{Bottom: 1},
						BorderColor: p.Line,
					},
					Children: cells,
				})
			}

			return core.View{Style: core.Style{Gap: specSpace4}, Children: rows}
		})},
	}

	importPreview := core.Show{
		When: func() bool {
			_ = rev.Get()
			return ed.LocalizationImportPreview() != nil
		},
		Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				_ = rev.Get()
				prev := ed.LocalizationImportPreview()
				if prev == nil {
					return nil
				}
				p := ed.Palette(cx)
				sourceName := prev.SourcePath
				if sourceName == "" {
					sourceName = strings.ToUpper(prev.Format)
				} else {
					sourceName = filepath.Base(sourceName)
				}
				titleText := ed.T("l10nPanel.importNoChanges", l10n.Param("source", sourceName))
				if len(prev.Changes) > 0 {
					titleText = ed.T("l10nPanel.importPreviewTitle",
						l10n.Param("count", len(prev.Changes)),
						l10n.Param("source", sourceName),
					)
				}

				rows := make([]core.Node, 0, len(prev.Changes))
				for _, ch := range prev.Changes {
					id := fmt.Sprintf("l10n-import-change-%s-%s", ch.Locale, ch.Key)
					keyText := ch.Key
					if ch.PluralCategory != "" {
						id += "-" + ch.PluralCategory
						keyText += " [" + ch.PluralCategory + "]"
					}
					beforeText := ch.Before
					if beforeText == "" {
						beforeText = ed.T("l10nPanel.importEmptyCell")
					}
					rows = append(rows, core.View{
						TestID: id,
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          specSpace8,
							Padding:      core.Symmetric(specSpace4, specSpace8),
							Background:   p.Inset,
							CornerRadius: specRadiusControl,
						},
						Children: []core.Node{
							core.Text{
								Content: ch.Locale,
								Style: core.Style{
									FontFamily: core.FontMonospace,
									FontSize:   11,
									FontWeight: core.FontWeightSemibold,
									Color:      p.Accent.Fg,
									Width:      core.Pt(56),
									FlexShrink: core.NoShrink,
								},
							},
							core.Text{
								Content: keyText,
								Style: core.Style{
									FontFamily: core.FontMonospace,
									FontSize:   11,
									FontWeight: core.FontWeightSemibold,
									Color:      p.TextPrimary,
									Width:      core.Pt(160),
									FlexShrink: core.NoShrink,
								},
							},
							core.Text{
								Content: beforeText,
								Style: core.Style{
									FontSize: 11.5,
									Color:    p.TextFaint,
									FlexGrow: 1,
								},
							},
							specIcon(lucide.ArrowRight, 12, p.TextFaint),
							core.Text{
								Content: ch.After,
								Style: core.Style{
									FontSize:   11.5,
									FontWeight: core.FontWeightSemibold,
									Color:      p.Added.Fg,
									FlexGrow:   1,
								},
							},
						},
					})
				}

				children := []core.Node{
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        specSpace8,
						},
						Children: []core.Node{
							specIcon(lucide.FileText, 14, p.Accent.Fg),
							core.Text{
								TestID:  "l10n-import-preview-title",
								Content: titleText,
								Style: core.Style{
									FontSize:   12,
									FontWeight: core.FontWeightSemibold,
									Color:      p.TextPrimary,
									FlexGrow:   1,
								},
							},
							specPanelButton(p, specPanelButtonSpec{
								TestID:   "l10n-import-cancel",
								Text:     ed.T("l10nPanel.importCancel"),
								Label:    ed.T("l10nPanel.importCancel"),
								Variant:  specBtnGhost,
								Compact:  true,
								Disabled: disabled,
								OnPress:  ed.CancelLocalizationImport,
							}),
							specPanelButton(p, specPanelButtonSpec{
								TestID:  "l10n-import-apply",
								Text:    ed.T("l10nPanel.importApply"),
								Icon:    lucide.Check,
								Label:   ed.T("l10nPanel.importApply"),
								Variant: specBtnPrimary,
								Compact: true,
								Disabled: func() bool {
									return disabled() || len(prev.Changes) == 0
								},
								OnPress: func() { ed.reportLocalizationError(ed.ApplyLocalizationImport()) },
							}),
						},
					},
				}
				if len(rows) > 0 {
					children = append(children, core.View{
						Style: core.Style{
							Gap:       specSpace4,
							MaxHeight: core.Pt(112),
						},
						Children: rows,
					})
				}

				return core.View{
					TestID: "l10n-import-preview",
					Style: core.Style{
						Padding:     core.Symmetric(specSpace8, specSpace16),
						Gap:         specSpace8,
						Background:  p.Raised,
						Borders:     core.Edges{Bottom: 1},
						BorderColor: p.LineRaised,
						FlexShrink:  core.NoShrink,
					},
					Children: children,
				}
			})
		},
	}

	return specPanelContainer(cx, p, "l10n-panel", ed.T("l10nPanel.title"), 272, header, errorBanner, previewBar, importPreview, table)
}

func localizationCell(cx *core.Scope, p theme.Palette, ed *Editor, rev *core.Signal[uint64], loc, key string, isPlural bool, disabled func() bool) core.Node {
	isMissing := func() bool {
		_ = rev.Get()
		return ed.LocalizationIsMissing(loc, key)
	}

	// Missing translation badge placed at the top of the cell with warning token + alert icon (never color alone).
	editors := []core.Node{
		core.Show{
			When: isMissing,
			Then: func(cx *core.Scope) core.Node {
				p := ed.Palette(cx)
				return core.View{
					TestID: "l10n-missing-" + loc + "-" + key,
					Style: core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        specSpace4,
					},
					Children: []core.Node{
						specIcon(lucide.TriangleAlert, 13, p.Warning.Fg),
						core.Text{
							Content: ed.T("l10nPanel.missingTranslation"),
							Style: core.Style{
								FontSize:   11,
								FontWeight: core.FontWeightSemibold,
								Color:      p.Warning.Fg,
							},
						},
					},
				}
			},
		},
	}

	if !isPlural {
		editors = append(editors, ui.Input{
			TestID:      "l10n-input-" + loc + "-" + key,
			Label:       fmt.Sprintf("%s (%s)", key, loc),
			Placeholder: ed.T("l10nPanel.missingTranslation"),
			Style:       specInputStyle(p),
			Disabled:    disabled,
			Value: func() string {
				_ = rev.Get()
				v, _ := ed.LocalizationValue(loc, key)
				return v
			},
			OnChange: func(text string) {
				ed.reportLocalizationError(ed.SetLocalizationString(loc, key, text))
			},
		})
	} else {
		for _, category := range pluralCategories {
			cat := category
			editors = append(editors, core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        specSpace8,
				},
				Children: []core.Node{
					core.Text{
						Content: cat,
						Style: core.Style{
							Width:      core.Pt(40),
							FontFamily: core.FontMonospace,
							FontSize:   11,
							FontWeight: core.FontWeightSemibold,
							Color:      p.TextFaint,
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 1},
						Children: []core.Node{ui.Input{
							TestID:      fmt.Sprintf("l10n-plural-%s-%s-%s", loc, key, cat),
							Label:       fmt.Sprintf("%s %s (%s)", key, cat, loc),
							Placeholder: cat,
							Style:       specInputStyle(p),
							Disabled:    disabled,
							Value: func() string {
								_ = rev.Get()
								forms, _ := ed.LocalizationPlural(loc, key)
								return pluralFormField(forms, cat)
							},
							OnChange: func(text string) {
								ed.reportLocalizationError(ed.SetLocalizationPluralForm(loc, key, cat, text))
							},
						}},
					},
				},
			})
		}
	}

	editors = append(editors, core.Show{
		When: func() bool {
			_ = rev.Get()
			return ed.LocalizationPreviewOpen() && !ed.LocalizationIsMissing(loc, key)
		},
		Then: func(cx *core.Scope) core.Node {
			p := ed.Palette(cx)
			return core.View{
				Style: core.Style{
					Padding:      core.Symmetric(specSpace4, specSpace8),
					CornerRadius: specRadiusControl,
					Background:   p.Inset,
					BorderWidth:  1,
					BorderColor:  p.Line,
				},
				Children: []core.Node{
					core.Text{
						TestID: "l10n-preview-" + loc + "-" + key,
						ContentFunc: func() string {
							_ = rev.Get()
							rendered, err := ed.LocalizationPreviewWithSampleArgs(loc, key)
							if err != nil {
								return err.Error()
							}
							return rendered
						},
						StyleFunc: func() core.Style {
							_ = rev.Get()
							col := p.TextSecondary
							if _, err := ed.LocalizationPreviewWithSampleArgs(loc, key); err != nil {
								col = p.Removed.Fg
							}
							return core.Style{
								FontSize: 11.5,
								Color:    col,
							}
						},
					},
				},
			}
		},
	})

	return core.View{
		TestID: "l10n-cell-" + loc + "-" + key,
		StyleFunc: func() core.Style {
			bg := p.Raised
			border := p.LineRaised
			if isMissing() {
				bg = p.Warning.Fill
				border = p.Warning.Edge
			}
			return core.Style{
				FlexGrow:     1,
				FlexBasis:    core.Pt(188),
				Padding:      core.All(specSpace8),
				Gap:          specSpace4,
				CornerRadius: specRadiusButton,
				BorderWidth:  1,
				BorderColor:  border,
				Background:   bg,
			}
		},
		Children: editors,
	}
}

func pluralFormField(forms l10n.PluralForms, category string) string {
	switch category {
	case "zero":
		return forms.Zero
	case "one":
		return forms.One
	case "two":
		return forms.Two
	case "few":
		return forms.Few
	case "many":
		return forms.Many
	case "other":
		return forms.Other
	default:
		return ""
	}
}
