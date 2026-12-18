package gamecli

import (
	"bytes"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/gamecli/internal/datatablexlsx"
	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd"
)

var datatableVerbs = []string{"import"}

// datatableCommand imports spreadsheet files (.csv or .xlsx) into canonical version 1 YAML data tables.
var datatableCommand = &command{
	name:        "datatable",
	args:        "import [flags] <input> <output.yaml>",
	summary:     "Import a CSV or XLSX spreadsheet into a canonical version 1 YAML data table",
	define:      defineDataTable,
	prepareArgs: normalizeDataTableArgs,
	complete: map[string]completion{
		"header-rows": oneOf("name", "name,comment", "name,type", "name,comment,type", "name,comment,type,side"),
		"":            filePaths,
	},
}

func defineDataTable(a *app, fs *flag.FlagSet) func() error {
	sheet := fs.String("sheet", "", "worksheet name to read from an .xlsx workbook (defaults to the first sheet)")
	headerRows := fs.String("header-rows", "name", "comma-separated header row kinds in order (name is required; comment, type, and side are optional)")

	return func() error {
		if fs.NArg() == 0 {
			return usagef("expected subcommand %s", strings.Join(datatableVerbs, ", "))
		}
		verb, args := fs.Arg(0), fs.Args()[1:]
		if verb != "import" {
			return usagef("unknown subcommand %q (want %s)", verb, strings.Join(datatableVerbs, ", "))
		}
		if len(args) != 2 {
			return usagef("import expects <input> <output.yaml>, got %d argument(s)", len(args))
		}
		return runDataTableImport(a, dataTableImportOptions{
			inputPath:  args[0],
			outputPath: args[1],
			sheet:      *sheet,
			headerRows: *headerRows,
		})
	}
}

// normalizeDataTableArgs moves flags placed after `import <input> <output.yaml>` ahead of
// positional arguments so both `game datatable import in.csv out.yaml --header-rows name,type`
// and `game datatable --header-rows name,type import in.csv out.yaml` parse cleanly.
func normalizeDataTableArgs(args []string) []string {
	var flags, pos []string
	sawDashDash := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			sawDashDash = true
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			name, hasEq := trimFlagName(arg)
			flags = append(flags, arg)
			if !hasEq && (name == "sheet" || name == "header-rows") && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		pos = append(pos, arg)
	}
	if sawDashDash {
		flags = append(flags, "--")
	}
	return append(flags, pos...)
}

func trimFlagName(arg string) (name string, hasEq bool) {
	s := strings.TrimPrefix(arg, "--")
	if s == arg {
		s = strings.TrimPrefix(arg, "-")
	}
	if idx := strings.IndexByte(s, '='); idx >= 0 {
		return s[:idx], true
	}
	return s, false
}

type dataTableImportOptions struct {
	inputPath  string
	outputPath string
	sheet      string
	headerRows string
}

type headerRowKind string

const (
	headerName    headerRowKind = "name"
	headerComment headerRowKind = "comment"
	headerType    headerRowKind = "type"
	headerSide    headerRowKind = "side"
)

func parseHeaderRowKinds(spec string) ([]headerRowKind, error) {
	parts := strings.Split(spec, ",")
	out := make([]headerRowKind, 0, len(parts))
	seen := make(map[headerRowKind]bool, len(parts))
	for _, raw := range parts {
		tok := headerRowKind(strings.ToLower(strings.TrimSpace(raw)))
		if tok == "" {
			return nil, usagef("--header-rows must not contain empty entries (got %q)", spec)
		}
		switch tok {
		case headerName, headerComment, headerType, headerSide:
		default:
			return nil, usagef("unknown header row kind %q (want name, comment, type, or side)", raw)
		}
		if seen[tok] {
			return nil, usagef("duplicate header row kind %q in --header-rows", tok)
		}
		seen[tok] = true
		out = append(out, tok)
	}
	if !seen[headerName] {
		return nil, usagef("--header-rows must include %q (got %q)", headerName, spec)
	}
	return out, nil
}

type importColType struct {
	explicit  bool
	kind      datatable.ValueKind
	intSigned bool
	intUint   bool
	elem      *importColType
}

func parseImportColType(raw string) (importColType, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return importColType{}, nil
	}
	if rest, ok := strings.CutPrefix(s, "[]"); ok {
		elem, err := parseImportColType(rest)
		if err != nil || !elem.explicit || elem.kind == datatable.KindList {
			return importColType{}, fmt.Errorf("unknown type %q", raw)
		}
		return importColType{explicit: true, kind: datatable.KindList, elem: &elem}, nil
	}
	if strings.HasPrefix(s, "list<") && strings.HasSuffix(s, ">") {
		inner := s[len("list<") : len(s)-1]
		elem, err := parseImportColType(inner)
		if err != nil || !elem.explicit || elem.kind == datatable.KindList {
			return importColType{}, fmt.Errorf("unknown type %q", raw)
		}
		return importColType{explicit: true, kind: datatable.KindList, elem: &elem}, nil
	}
	if base, ok := strings.CutSuffix(s, "[]"); ok {
		elem, err := parseImportColType(base)
		if err != nil || !elem.explicit || elem.kind == datatable.KindList {
			return importColType{}, fmt.Errorf("unknown type %q", raw)
		}
		return importColType{explicit: true, kind: datatable.KindList, elem: &elem}, nil
	}

	switch s {
	case "string", "str", "text":
		return importColType{explicit: true, kind: datatable.KindString}, nil
	case "number", "num", "float", "float32", "float64":
		return importColType{explicit: true, kind: datatable.KindNumber}, nil
	case "int", "int8", "int16", "int32", "int64":
		return importColType{explicit: true, kind: datatable.KindNumber, intSigned: true}, nil
	case "uint", "uint8", "uint16", "uint32", "uint64":
		return importColType{explicit: true, kind: datatable.KindNumber, intUint: true}, nil
	case "bool", "boolean":
		return importColType{explicit: true, kind: datatable.KindBool}, nil
	case "duration":
		return importColType{explicit: true, kind: datatable.KindDuration}, nil
	case "expr":
		return importColType{explicit: true, kind: datatable.KindExpr}, nil
	case "list":
		return importColType{explicit: true, kind: datatable.KindList}, nil
	case "null":
		return importColType{explicit: true, kind: datatable.KindNull}, nil
	default:
		return importColType{}, fmt.Errorf("unknown type %q (want string, number, int, uint, float, bool, duration, list, []T, expr, or null)", raw)
	}
}

func (ct importColType) parseCell(raw string) (datatable.Value, bool, error) {
	trimmed := strings.TrimSpace(raw)
	if !ct.explicit {
		if raw == "" {
			return datatable.Value{}, false, nil
		}
		if strings.EqualFold(trimmed, "null") {
			return datatable.NullValue(), true, nil
		}
		return normalizeInferredNumber(datatable.InferValue(raw)), true, nil
	}

	switch ct.kind {
	case datatable.KindString:
		return datatable.StringValue(raw), true, nil
	case datatable.KindNull:
		if trimmed == "" || strings.EqualFold(trimmed, "null") {
			return datatable.NullValue(), true, nil
		}
		return normalizeInferredNumber(datatable.InferValue(raw)), true, nil
	case datatable.KindList:
		if trimmed == "" || trimmed == "[]" {
			return datatable.ListValue(), true, nil
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			v, err := datatable.ParseValue(datatable.KindList, trimmed)
			if err != nil {
				return datatable.Value{}, false, err
			}
			if ct.elem == nil {
				for i := range v.List {
					v.List[i] = normalizeInferredNumber(v.List[i])
				}
				return v, true, nil
			}
			items := make([]datatable.Value, len(v.List))
			for i, item := range v.List {
				if item.Kind == datatable.KindNull && ct.elem.kind != datatable.KindNull && ct.elem.kind != datatable.KindString {
					return datatable.Value{}, false, fmt.Errorf("element %d: null is not valid for %s", i, ct.elem.kind)
				}
				pv, err := ct.elem.parseElement(item.Display())
				if err != nil {
					return datatable.Value{}, false, fmt.Errorf("element %d: %w", i, err)
				}
				items[i] = pv
			}
			return datatable.ListValue(items...), true, nil
		}
		parts := strings.Split(trimmed, ",")
		items := make([]datatable.Value, 0, len(parts))
		for i, p := range parts {
			itemText := strings.TrimSpace(p)
			if ct.elem != nil {
				pv, err := ct.elem.parseElement(itemText)
				if err != nil {
					return datatable.Value{}, false, fmt.Errorf("element %d (%q): %w", i, itemText, err)
				}
				items = append(items, pv)
			} else {
				items = append(items, normalizeInferredNumber(datatable.InferValue(itemText)))
			}
		}
		return datatable.ListValue(items...), true, nil
	default:
		if trimmed == "" {
			return datatable.Value{}, false, nil
		}
		if strings.EqualFold(trimmed, "null") {
			return datatable.NullValue(), true, nil
		}
		val, err := ct.parseElement(raw)
		if err != nil {
			return datatable.Value{}, false, err
		}
		return val, true, nil
	}
}

func (ct importColType) parseElement(raw string) (datatable.Value, error) {
	trimmed := strings.TrimSpace(raw)
	switch ct.kind {
	case datatable.KindString:
		return datatable.StringValue(raw), nil
	case datatable.KindNull:
		if trimmed == "" || strings.EqualFold(trimmed, "null") {
			return datatable.NullValue(), nil
		}
		return normalizeInferredNumber(datatable.InferValue(raw)), nil
	default:
		val, err := datatable.ParseValue(ct.kind, raw)
		if err != nil {
			return datatable.Value{}, err
		}
		if ct.kind == datatable.KindNumber {
			val = normalizeInferredNumber(val)
			if ct.intSigned {
				if _, ok := val.Int64(); !ok {
					return datatable.Value{}, fmt.Errorf("invalid integer %q", raw)
				}
			} else if ct.intUint {
				if _, ok := val.Uint64(); !ok {
					return datatable.Value{}, fmt.Errorf("invalid unsigned integer %q", raw)
				}
			}
		}
		return val, nil
	}
}

func normalizeInferredNumber(v datatable.Value) datatable.Value {
	if v.Kind == datatable.KindList {
		out := make([]datatable.Value, len(v.List))
		for i, it := range v.List {
			out[i] = normalizeInferredNumber(it)
		}
		return datatable.ListValue(out...)
	}
	if v.Kind != datatable.KindNumber {
		return v
	}
	s := strings.TrimSpace(v.Text)
	if strings.HasPrefix(s, "-") {
		if f, err := strconv.ParseFloat(s, 64); err == nil && f == 0 && !math.IsNaN(f) {
			return datatable.IntValue(0)
		}
	}
	return v
}

func readSpreadsheetRows(inputPath, sheet string) ([][]string, error) {
	ext := strings.ToLower(filepath.Ext(inputPath))
	switch ext {
	case ".csv":
		if strings.TrimSpace(sheet) != "" {
			return nil, usagef("-sheet is only valid for .xlsx inputs, not %s", ext)
		}
		data, err := os.ReadFile(inputPath)
		if err != nil {
			return nil, err
		}
		data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
		r := csv.NewReader(bytes.NewReader(data))
		r.FieldsPerRecord = -1
		rows, err := r.ReadAll()
		if err != nil {
			return nil, fmt.Errorf("parse CSV %s: %w", inputPath, err)
		}
		return rows, nil
	case ".xlsx":
		return datatablexlsx.ReadSheet(inputPath, sheet)
	default:
		return nil, fmt.Errorf("unsupported input format %q (want .csv or .xlsx)", ext)
	}
}

type importColumn struct {
	index int
	name  string
	typ   importColType
	skip  bool
}

func buildImportedDocument(inputPath string, rawRows [][]string, headerKinds []headerRowKind) (*datatable.Document, error) {
	if len(rawRows) < len(headerKinds) {
		return nil, fmt.Errorf("%s has %d row(s), need at least %d header row(s)", inputPath, len(rawRows), len(headerKinds))
	}

	var nameRow, typeRow, sideRow []string
	for i, kind := range headerKinds {
		switch kind {
		case headerName:
			nameRow = rawRows[i]
		case headerType:
			typeRow = rawRows[i]
		case headerSide:
			sideRow = rawRows[i]
		case headerComment:
			// Designer comment row is documentation in the spreadsheet only.
		}
	}
	dataRows := rawRows[len(headerKinds):]

	colAt := func(row []string, idx int) string {
		if idx < len(row) {
			return row[idx]
		}
		return ""
	}

	seenCols := make(map[string]string, len(nameRow))
	cols := make([]importColumn, len(nameRow))
	for i, rawName := range nameRow {
		name := strings.TrimSpace(rawName)
		if name == "" {
			// Verify no data row has a non-empty value in an unnamed column.
			for rIdx, row := range dataRows {
				if val := strings.TrimSpace(colAt(row, i)); val != "" {
					return nil, fmt.Errorf("%s: row %d, column %d: value %q has no column name in header", inputPath, len(headerKinds)+rIdx+1, i+1, val)
				}
			}
			cols[i] = importColumn{index: i, skip: true}
			continue
		}
		lower := strings.ToLower(name)
		if prev, dup := seenCols[lower]; dup {
			return nil, fmt.Errorf("%s: duplicate column %q in header (already declared as %q)", inputPath, name, prev)
		}
		seenCols[lower] = name

		col := importColumn{index: i, name: name}
		if sideRow != nil {
			sideText := strings.ToLower(strings.TrimSpace(colAt(sideRow, i)))
			switch sideText {
			case "":
				// Default side is both.
			case "none", "-":
				col.skip = true
			default:
				if _, err := datatable.ParseSide(sideText); err != nil {
					return nil, fmt.Errorf("%s: column %q: invalid side %q (want both, client, server, or none)", inputPath, name, colAt(sideRow, i))
				}
			}
		}
		if typeRow != nil && !col.skip {
			ct, err := parseImportColType(colAt(typeRow, i))
			if err != nil {
				return nil, fmt.Errorf("%s: column %q: %w", inputPath, name, err)
			}
			col.typ = ct
		}
		cols[i] = col
	}

	doc := datatable.NewDocument()
	for rIdx, row := range dataRows {
		sourceRowNum := len(headerKinds) + rIdx + 1
		// Reject non-empty cells past the named header columns before skipping blank rows.
		for cIdx := len(cols); cIdx < len(row); cIdx++ {
			if val := strings.TrimSpace(row[cIdx]); val != "" {
				return nil, fmt.Errorf("%s: row %d, column %d: value %q has no column name in header", inputPath, sourceRowNum, cIdx+1, val)
			}
		}
		// Skip rows where every exported (non-skipped) column is blank, including
		// trailing blank lines and designer-note-only rows in side=none columns.
		allExportedEmpty := true
		for _, col := range cols {
			if col.skip {
				continue
			}
			if strings.TrimSpace(colAt(row, col.index)) != "" {
				allExportedEmpty = false
				break
			}
		}
		if allExportedEmpty {
			continue
		}

		cells := make([]datatable.Cell, 0, len(cols))
		for _, col := range cols {
			if col.skip {
				continue
			}
			raw := colAt(row, col.index)
			val, include, err := col.typ.parseCell(raw)
			if err != nil {
				return nil, fmt.Errorf("%s: row %d, column %q: %w", inputPath, sourceRowNum, col.name, err)
			}
			if !include {
				continue
			}
			cells = append(cells, datatable.Cell{Key: col.name, Value: val})
		}
		if _, err := doc.AppendRow(cells...); err != nil {
			return nil, fmt.Errorf("%s: row %d: %w", inputPath, sourceRowNum, err)
		}
	}
	return doc, nil
}

func runDataTableImport(a *app, opts dataTableImportOptions) error {
	headerKinds, err := parseHeaderRowKinds(opts.headerRows)
	if err != nil {
		return err
	}
	rawRows, err := readSpreadsheetRows(opts.inputPath, opts.sheet)
	if err != nil {
		return err
	}
	doc, err := buildImportedDocument(opts.inputPath, rawRows, headerKinds)
	if err != nil {
		return err
	}
	outBytes, err := doc.Marshal()
	if err != nil {
		return err
	}
	// Verify the emitted bytes parse cleanly back as a canonical version 1 document.
	if _, err := datatable.ParseDocument(opts.outputPath, outBytes); err != nil {
		return fmt.Errorf("internal: generated invalid YAML: %w", err)
	}

	absOut, err := filepath.Abs(opts.outputPath)
	if err != nil {
		return err
	}
	root, inProject := editorcmd.ProjectRoot(absOut)
	var (
		editorRun []string
		hasEditor bool
	)
	if inProject {
		editorRun, hasEditor, err = projectEditor(root)
		if err != nil {
			return err
		}
	}

	// Snapshot any prior output file so a failed typed check leaves the repository untouched.
	var (
		hadPrior  bool
		priorData []byte
		priorPerm os.FileMode = 0o644
	)
	if info, statErr := os.Stat(opts.outputPath); statErr == nil && !info.IsDir() {
		hadPrior = true
		priorPerm = info.Mode().Perm()
		priorData, err = os.ReadFile(opts.outputPath)
		if err != nil {
			return err
		}
	} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}

	if err := writeFileAtomicPerm(opts.outputPath, outBytes, priorPerm); err != nil {
		return err
	}

	if hasEditor {
		var checkOut bytes.Buffer
		cmd := append(slices.Clone(editorRun), "-check", root)
		if err := a.goRun(root, cmd, &checkOut, a.stderr); err != nil {
			// Roll back the output file on typed validation failure.
			if hadPrior {
				_ = writeFileAtomicPerm(opts.outputPath, priorData, priorPerm)
			} else {
				_ = os.Remove(opts.outputPath)
			}
			return fmt.Errorf("typed validation failed via the project's editor (go %s in %s): %w", strings.Join(editorRun, " "), root, err)
		}
	} else if inProject {
		fmt.Fprintln(a.stderr, "datatable import: note: skipped typed data table checks without a compatible project editor command; run `game generate editor` and register row types to enable them")
	}

	fmt.Fprintf(a.stdout, "imported %d row(s) to %s\n", doc.RowCount(), opts.outputPath)
	return nil
}

func writeFileAtomicPerm(path string, content []byte, perm os.FileMode) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err = tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
