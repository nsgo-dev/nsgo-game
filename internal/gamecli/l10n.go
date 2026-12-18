package gamecli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/l10nkeys"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
)

var l10nVerbs = []string{"export", "import", "keys"}

// l10nCommand exchanges localization string tables with translators as CSV or
// gettext PO/POT files and reports used, missing, and unused message keys.
var l10nCommand = &command{
	name:    "l10n",
	args:    "export|import|keys [flags] [file|dir]",
	summary: "Export or import CSV and gettext PO/POT localization files, or report used, missing and unused message keys",
	define:  defineL10n,
	complete: map[string]completion{
		"in":     filePaths,
		"dir":    filePaths,
		"out":    filePaths,
		"format": oneOf("csv", "po", "pot", "text", "json"),
		"":       oneOf(l10nVerbs...),
	},
}

func defineL10n(a *app, fs *flag.FlagSet) func() error {
	inDir := inFlag(fs, ".", "project `directory` containing localization string tables and source files")
	locDir := fs.String("dir", "", "localization string tables `directory` relative to -in (auto-discovered when omitted)")
	format := fs.String("format", "", "exchange or report `format` (export: csv, po, or pot; import: csv or po, auto-detected from extension; keys: text or json)")
	locale := fs.String("locale", "", "target BCP-47 `locale` tag (required for export -format po; optional override for PO import)")
	source := fs.String("source", "en", "source BCP-47 `locale` for PO msgid text, CSV column order, and import placeholder validation")
	outPath := outFlag(fs, "", "output `file` for export (stdout when empty or -)")
	dryRun := fs.Bool("dry-run", false, "with import, validate and report changed locale files without writing")
	check := fs.Bool("check", false, "with keys, exit with an error if any used localization key is missing from tables")

	return func() error {
		if fs.NArg() == 0 {
			return usagef("expected one of %s", strings.Join(l10nVerbs, ", "))
		}
		verb, rest := fs.Arg(0), fs.Args()[1:]

		// Accept flags placed after the verb (for example `game l10n export -format csv -out build/strings.csv`).
		sub := flag.NewFlagSet("game l10n "+verb, flag.ContinueOnError)
		sub.SetOutput(a.stderr)
		subIn := sub.String("in", *inDir, "")
		subDir := sub.String("dir", *locDir, "")
		subFormat := sub.String("format", *format, "")
		subLocale := sub.String("locale", *locale, "")
		subSource := sub.String("source", *source, "")
		subOut := sub.String("out", *outPath, "")
		subDryRun := sub.Bool("dry-run", *dryRun, "")
		subCheck := sub.Bool("check", *check, "")
		if err := sub.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fs.Usage()
				return nil
			}
			return usagef("%v", err)
		}
		args := sub.Args()

		cfg := l10nConfig{
			projectDir: strings.TrimSpace(*subIn),
			locDir:     strings.TrimSpace(*subDir),
			format:     strings.ToLower(strings.TrimSpace(*subFormat)),
			locale:     strings.TrimSpace(*subLocale),
			source:     strings.TrimSpace(*subSource),
			outPath:    strings.TrimSpace(*subOut),
			dryRun:     *subDryRun,
			check:      *subCheck,
		}
		if cfg.projectDir == "" {
			cfg.projectDir = "."
		}
		if cfg.source == "" {
			cfg.source = "en"
		}

		switch verb {
		case "export":
			if cfg.dryRun {
				return usagef("-dry-run is for import")
			}
			if cfg.check {
				return usagef("-check is for keys")
			}
			if len(args) > 1 {
				return usagef("export takes at most one project directory")
			}
			if len(args) == 1 {
				cfg.projectDir = args[0]
			}
			return runL10nExport(a, cfg)

		case "import":
			if cfg.check {
				return usagef("-check is for keys")
			}
			if cfg.outPath != "" {
				return usagef("-out is for export")
			}
			if len(args) != 1 {
				return usagef("import takes one input .csv or .po file path")
			}
			return runL10nImport(a, cfg, args[0])

		case "keys":
			if cfg.dryRun {
				return usagef("-dry-run is for import")
			}
			if cfg.outPath != "" {
				return usagef("-out is for export")
			}
			if cfg.locale != "" {
				return usagef("-locale is for export and import")
			}
			if len(args) > 1 {
				return usagef("keys takes at most one project directory")
			}
			if len(args) == 1 {
				cfg.projectDir = args[0]
			}
			return runL10nKeys(a, cfg)

		default:
			return usagef("unknown verb %q; use %s", verb, strings.Join(l10nVerbs, ", "))
		}
	}
}

type l10nConfig struct {
	projectDir string
	locDir     string
	format     string
	locale     string
	source     string
	outPath    string
	dryRun     bool
	check      bool
}

type loadedLocaleTable struct {
	relPath string // slash-separated path relative to project root
	table   *l10n.StringTable
	raw     []byte
}

func loadProjectLocaleTables(root *os.Root, subDir string) (map[string]*loadedLocaleTable, []string, error) {
	fsys := root.FS()
	if subDir != "" {
		clean := path.Clean(filepath.ToSlash(subDir))
		if !fs.ValidPath(clean) {
			return nil, nil, fmt.Errorf("invalid localization directory %q: must be a project-relative path", subDir)
		}
		sub, err := fs.Sub(fsys, clean)
		if err != nil {
			return nil, nil, err
		}
		rep, err := l10nkeys.Scan(sub, l10nkeys.Options{})
		if err != nil {
			return nil, nil, err
		}
		out := make(map[string]*loadedLocaleTable, len(rep.Tables))
		locales := make([]string, 0, len(rep.Tables))
		for _, tf := range rep.Tables {
			rel := tf.Path
			if clean != "." {
				rel = path.Join(clean, tf.Path)
			}
			if _, dup := out[tf.Locale]; dup {
				return nil, nil, fmt.Errorf("duplicate localization table for locale %q (%s and %s)", tf.Locale, out[tf.Locale].relPath, rel)
			}
			out[tf.Locale] = &loadedLocaleTable{relPath: rel, table: tf.Table, raw: tf.Data}
			locales = append(locales, tf.Locale)
		}
		slices.Sort(locales)
		return out, locales, nil
	}

	rep, err := l10nkeys.Scan(fsys, l10nkeys.Options{})
	if err != nil {
		return nil, nil, err
	}
	out := make(map[string]*loadedLocaleTable, len(rep.Tables))
	locales := make([]string, 0, len(rep.Tables))
	for _, tf := range rep.Tables {
		if _, dup := out[tf.Locale]; dup {
			return nil, nil, fmt.Errorf("duplicate localization table for locale %q (%s and %s); specify -dir", tf.Locale, out[tf.Locale].relPath, tf.Path)
		}
		out[tf.Locale] = &loadedLocaleTable{relPath: tf.Path, table: tf.Table, raw: tf.Data}
		locales = append(locales, tf.Locale)
	}
	slices.Sort(locales)
	return out, locales, nil
}

func resolveSourceLocale(requested string, locales []string) string {
	norm := l10n.NormalizeLocale(requested)
	if slices.Contains(locales, norm) {
		return norm
	}
	if len(locales) > 0 {
		return locales[0]
	}
	return norm
}

func runL10nExport(a *app, cfg l10nConfig) error {
	format := cfg.format
	if format == "" {
		switch strings.ToLower(filepath.Ext(cfg.outPath)) {
		case ".csv":
			format = "csv"
		case ".po":
			format = "po"
		case ".pot":
			format = "pot"
		default:
			format = "csv"
		}
	}
	if format != "csv" && format != "po" && format != "pot" {
		return usagef("unsupported export -format %q (want csv, po, or pot)", format)
	}

	root, err := os.OpenRoot(cfg.projectDir)
	if err != nil {
		return err
	}
	defer root.Close()

	tablesByLocale, locales, err := loadProjectLocaleTables(root, cfg.locDir)
	if err != nil {
		return err
	}

	var buf bytes.Buffer
	switch format {
	case "csv":
		if len(locales) == 0 {
			return fmt.Errorf("no localization string tables found under %s", cfg.projectDir)
		}
		srcLoc := resolveSourceLocale(cfg.source, locales)
		ordered := make([]*l10n.StringTable, 0, len(locales))
		if srcTbl, ok := tablesByLocale[srcLoc]; ok {
			ordered = append(ordered, srcTbl.table)
		}
		for _, loc := range locales {
			if loc == srcLoc {
				continue
			}
			ordered = append(ordered, tablesByLocale[loc].table)
		}
		if err := l10n.ExportTablesCSV(&buf, ordered, l10n.CSVOptions{}); err != nil {
			return err
		}

	case "po":
		if cfg.locale == "" {
			return usagef("export -format po requires -locale")
		}
		targetLoc := l10n.NormalizeLocale(cfg.locale)
		if err := l10n.ValidateLocale(targetLoc); err != nil {
			return fmt.Errorf("invalid -locale %q: %w", cfg.locale, err)
		}
		targetEntry, ok := tablesByLocale[targetLoc]
		if !ok {
			return fmt.Errorf("locale %q not found in project string tables (available: %s)", targetLoc, strings.Join(locales, ", "))
		}
		var srcTable *l10n.StringTable
		srcLoc := resolveSourceLocale(cfg.source, locales)
		if srcEntry, ok := tablesByLocale[srcLoc]; ok {
			srcTable = srcEntry.table
		}
		refs := collectPOReferences(root.FS())
		if err := l10n.ExportPO(&buf, srcTable, targetEntry.table, l10n.POOptions{
			References: refs,
		}); err != nil {
			return err
		}

	case "pot":
		opts := l10nkeys.Options{}
		if cfg.locDir != "" {
			clean := path.Clean(filepath.ToSlash(cfg.locDir))
			if !fs.ValidPath(clean) {
				return fmt.Errorf("invalid localization directory %q: must be a project-relative path", cfg.locDir)
			}
			opts.TableDir = clean
		}
		rep, err := l10nkeys.Scan(root.FS(), opts)
		if err != nil {
			return err
		}
		var srcTable *l10n.StringTable
		srcLoc := resolveSourceLocale(cfg.source, locales)
		if srcEntry, ok := tablesByLocale[srcLoc]; ok {
			srcTable = srcEntry.table
		}
		refs := make(map[string][]string, len(rep.Used))
		pluralKeys := make(map[string]bool)
		extraKeys := make([]string, 0, len(rep.Used))
		for _, uk := range rep.Used {
			extraKeys = append(extraKeys, uk.Key)
			for _, u := range uk.Usages {
				refs[uk.Key] = append(refs[uk.Key], u.Location())
				if u.Plural {
					pluralKeys[uk.Key] = true
				}
			}
		}
		if err := l10n.ExportPOT(&buf, srcTable, extraKeys, l10n.POOptions{
			References: refs,
			PluralKeys: pluralKeys,
		}); err != nil {
			return err
		}
	}

	if cfg.outPath == "" || cfg.outPath == "-" {
		_, err := a.stdout.Write(buf.Bytes())
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cfg.outPath), 0o755); err != nil {
		return err
	}
	if err := writeFileAtomicPath(cfg.outPath, buf.Bytes()); err != nil {
		return err
	}
	fmt.Fprintln(a.stdout, cfg.outPath)
	return nil
}

func writeFileAtomicPath(dst string, data []byte) error {
	dir := filepath.Dir(dst)
	tmp, err := os.CreateTemp(dir, ".l10n-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func collectPOReferences(fsys fs.FS) map[string][]string {
	rep, err := l10nkeys.Scan(fsys, l10nkeys.Options{})
	if err != nil {
		return nil
	}
	refs := make(map[string][]string, len(rep.Used))
	for _, uk := range rep.Used {
		for _, u := range uk.Usages {
			refs[uk.Key] = append(refs[uk.Key], u.Location())
		}
	}
	return refs
}

func runL10nImport(a *app, cfg l10nConfig, inputPath string) error {
	format := cfg.format
	if format == "" {
		switch strings.ToLower(filepath.Ext(inputPath)) {
		case ".csv":
			format = "csv"
		case ".po":
			format = "po"
		default:
			return usagef("cannot detect format from %q; specify -format csv or -format po", inputPath)
		}
	}
	if format != "csv" && format != "po" {
		return usagef("unsupported import -format %q (want csv or po)", format)
	}

	root, err := os.OpenRoot(cfg.projectDir)
	if err != nil {
		return err
	}
	defer root.Close()

	tablesByLocale, locales, err := loadProjectLocaleTables(root, cfg.locDir)
	if err != nil {
		return err
	}
	if len(locales) == 0 {
		return fmt.Errorf("no localization string tables found under %s", cfg.projectDir)
	}

	f, err := os.Open(inputPath)
	if err != nil {
		return err
	}
	defer f.Close()

	incoming := make(map[string]*l10n.StringTable)
	var fuzzyKeys []string
	switch format {
	case "csv":
		res, err := l10n.ImportTablesCSV(f, l10n.CSVOptions{})
		if err != nil {
			return err
		}
		for _, loc := range res.Locales {
			if _, known := tablesByLocale[loc]; !known {
				return fmt.Errorf("unknown locale %q in %s (project locales: %s)", loc, inputPath, strings.Join(locales, ", "))
			}
			incoming[loc] = res.Tables[loc]
		}

	case "po":
		locOverride := ""
		if cfg.locale != "" {
			locOverride = l10n.NormalizeLocale(cfg.locale)
			if err := l10n.ValidateLocale(locOverride); err != nil {
				return fmt.Errorf("invalid -locale %q: %w", cfg.locale, err)
			}
		}
		res, err := l10n.ImportPO(f, locOverride)
		if err != nil {
			return err
		}
		if _, known := tablesByLocale[res.Locale]; !known {
			return fmt.Errorf("unknown locale %q in %s (project locales: %s)", res.Locale, inputPath, strings.Join(locales, ", "))
		}
		incoming[res.Locale] = res.Table
		fuzzyKeys = res.Fuzzy
	}

	// Merge every incoming locale first so placeholder validation checks the
	// resulting tables atomically before touching disk.
	merged := make(map[string]*l10n.StringTable, len(incoming))
	for loc, inc := range incoming {
		m, err := l10n.MergeStringTable(tablesByLocale[loc].table, inc)
		if err != nil {
			return err
		}
		merged[loc] = m
	}

	srcLoc := resolveSourceLocale(cfg.source, locales)
	var sourceTable *l10n.StringTable
	if m, ok := merged[srcLoc]; ok {
		sourceTable = m
	} else if existing, ok := tablesByLocale[srcLoc]; ok {
		sourceTable = existing.table
	}

	importLocales := make([]string, 0, len(merged))
	for loc := range merged {
		importLocales = append(importLocales, loc)
	}
	slices.Sort(importLocales)

	type pendingWrite struct {
		relPath string
		data    []byte
	}
	var writes []pendingWrite

	for _, loc := range importLocales {
		m := merged[loc]
		if sourceTable != nil && loc != sourceTable.Locale {
			if err := l10n.ValidateTablePlaceholders(sourceTable, m); err != nil {
				return err
			}
		}
		encoded, err := l10n.EncodeYAML(m)
		if err != nil {
			return err
		}
		existing := tablesByLocale[loc]
		if bytes.Equal(encoded, existing.raw) {
			continue
		}
		if !fs.ValidPath(existing.relPath) {
			return fmt.Errorf("refusing to write invalid path %q", existing.relPath)
		}
		writes = append(writes, pendingWrite{relPath: existing.relPath, data: encoded})
	}

	if len(fuzzyKeys) > 0 {
		fmt.Fprintf(a.stderr, "l10n: skipped %d fuzzy PO entries: %s\n", len(fuzzyKeys), strings.Join(fuzzyKeys, ", "))
	}

	if len(writes) == 0 {
		fmt.Fprintln(a.stdout, "no changes")
		return nil
	}

	for _, w := range writes {
		displayPath := filepath.Join(cfg.projectDir, filepath.FromSlash(w.relPath))
		if !cfg.dryRun {
			if err := writeFileInRoot(root, w.relPath, w.data); err != nil {
				return err
			}
		}
		fmt.Fprintln(a.stdout, displayPath)
	}
	return nil
}

// writeFileInRoot atomically writes data to relPath inside root, refusing invalid
// paths or escapes outside root.
func writeFileInRoot(root *os.Root, relPath string, data []byte) error {
	clean := path.Clean(relPath)
	if !fs.ValidPath(clean) {
		return fmt.Errorf("invalid project-relative path %q", relPath)
	}
	tmpPath := clean + ".tmp"
	if !fs.ValidPath(tmpPath) {
		return fmt.Errorf("invalid temporary path %q", tmpPath)
	}
	f, err := root.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, bytes.NewReader(data)); err != nil {
		_ = f.Close()
		_ = root.Remove(tmpPath)
		return err
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(tmpPath)
		return err
	}
	if err := root.Rename(tmpPath, clean); err != nil {
		_ = root.Remove(tmpPath)
		return err
	}
	return nil
}

type l10nKeysJSONReport struct {
	Locales []string             `json:"locales"`
	Used    []l10nkeys.UsedKey   `json:"used"`
	Missing []l10nkeys.Usage     `json:"missing"`
	Unused  []l10nkeys.UnusedKey `json:"unused"`
}

func runL10nKeys(a *app, cfg l10nConfig) error {
	format := cfg.format
	if format == "" {
		format = "text"
	}
	if format != "text" && format != "json" {
		return usagef("unsupported keys -format %q (want text or json)", format)
	}

	root, err := os.OpenRoot(cfg.projectDir)
	if err != nil {
		return err
	}
	defer root.Close()

	opts := l10nkeys.Options{}
	if cfg.locDir != "" {
		clean := path.Clean(filepath.ToSlash(cfg.locDir))
		if !fs.ValidPath(clean) {
			return fmt.Errorf("invalid localization directory %q: must be a project-relative path", cfg.locDir)
		}
		opts.TableDir = clean
	}
	rep, err := l10nkeys.Scan(root.FS(), opts)
	if err != nil {
		return err
	}

	if format == "json" {
		payload := l10nKeysJSONReport{
			Locales: rep.Locales,
			Used:    rep.Used,
			Missing: rep.Missing,
			Unused:  rep.Unused,
		}
		if payload.Locales == nil {
			payload.Locales = []string{}
		}
		if payload.Used == nil {
			payload.Used = []l10nkeys.UsedKey{}
		}
		if payload.Missing == nil {
			payload.Missing = []l10nkeys.Usage{}
		}
		if payload.Unused == nil {
			payload.Unused = []l10nkeys.UnusedKey{}
		}
		enc := json.NewEncoder(a.stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		if err := enc.Encode(payload); err != nil {
			return err
		}
	} else {
		fmt.Fprintf(a.stdout, "Used keys (%d):\n", len(rep.Used))
		for _, uk := range rep.Used {
			locs := make([]string, len(uk.Usages))
			for i, u := range uk.Usages {
				locs[i] = u.Location()
			}
			fmt.Fprintf(a.stdout, "  %s (%s)\n", uk.Key, strings.Join(locs, ", "))
		}
		fmt.Fprintf(a.stdout, "Missing keys (%d):\n", len(rep.Missing))
		for _, m := range rep.Missing {
			fmt.Fprintf(a.stdout, "  %s: %q (%s)\n", m.Location(), m.Key, m.Detail)
		}
		fmt.Fprintf(a.stdout, "Unused keys (%d):\n", len(rep.Unused))
		for _, u := range rep.Unused {
			fmt.Fprintf(a.stdout, "  %s (%s)\n", u.Key, strings.Join(u.Files, ", "))
		}
	}

	if cfg.check && len(rep.Missing) > 0 {
		if len(rep.Missing) == 1 {
			return errors.New("1 missing localization key")
		}
		return fmt.Errorf("%d missing localization keys", len(rep.Missing))
	}
	return nil
}
