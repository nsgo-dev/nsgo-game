package editor

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
)

// DataTableRange identifies an inclusive rectangular cell selection in the Data Table grid.
// StartRow and EndRow are 0-based indices into DataTableViewRows() (which matches document row
// order when unsorted and unfiltered); StartCol and EndCol are 0-based indices into DataTableColumns().
type DataTableRange struct {
	StartRow int
	EndRow   int
	StartCol int
	EndCol   int
}

// DataTablePasteCell describes one cell in a pending TSV paste preview.
type DataTablePasteCell struct {
	// DocRow is the 0-based document row index this cell targets (or will occupy when AddedRow is true).
	DocRow int
	// ColIndex is the 0-based column index in DataTableColumns(), or -1 when out of table bounds.
	ColIndex int
	// Col is the target column name, or "" when out of table bounds.
	Col string
	// Raw is the unescaped cell text parsed from the TSV input.
	Raw string
	// Before is the existing cell display text, or "" for new rows and absent cells.
	Before string
	// Value is the parsed datatable.Value when Err is nil.
	Value datatable.Value
	// AddedRow reports whether this cell belongs to a row appended past the current end of the table.
	AddedRow bool
	// Err holds the parse or validation error for this cell (such as *datatable.CellError), or nil when valid.
	Err error
}

// DataTablePastePreview summarizes a pending TSV paste operation before it is applied.
type DataTablePastePreview struct {
	// AnchorRow is the 0-based document row where the paste begins.
	AnchorRow int
	// AnchorCol is the starting column name.
	AnchorCol string
	// AnchorColIndex is the 0-based index of AnchorCol in DataTableColumns().
	AnchorColIndex int
	// RowCount is the number of rows in the pasted TSV input.
	RowCount int
	// ColCount is the widest row width (in columns) in the pasted TSV input.
	ColCount int
	// UpdatedRows is the number of existing rows modified by the paste.
	UpdatedRows int
	// AddedRows is the number of new rows the paste will append.
	AddedRows int
	// Cells lists every pasted cell in row-major order, including any per-cell validation errors.
	Cells []DataTablePasteCell
	// RowErrors holds any row-level or document-level validation errors not tied to a single pasted cell.
	RowErrors []error
}

// InvalidCount returns the number of invalid cells plus row-level validation errors.
func (p DataTablePastePreview) InvalidCount() int {
	n := len(p.RowErrors)
	for _, c := range p.Cells {
		if c.Err != nil {
			n++
		}
	}
	return n
}

// Valid reports whether every pasted cell and resulting row/document check passed.
func (p DataTablePastePreview) Valid() bool {
	return p.InvalidCount() == 0
}

func (p DataTablePastePreview) firstError() error {
	for _, c := range p.Cells {
		if c.Err != nil {
			return c.Err
		}
	}
	if len(p.RowErrors) > 0 {
		return p.RowErrors[0]
	}
	return nil
}

func (p DataTablePastePreview) clone() DataTablePastePreview {
	out := p
	if len(p.Cells) > 0 {
		out.Cells = make([]DataTablePasteCell, len(p.Cells))
		for i, c := range p.Cells {
			c.Value = c.Value.Clone()
			out.Cells[i] = c
		}
	}
	if len(p.RowErrors) > 0 {
		out.RowErrors = append([]error(nil), p.RowErrors...)
	}
	return out
}

type pendingDataTablePaste struct {
	preview DataTablePastePreview
	nextDoc *datatable.Document
}

// ParseDataTableTSV parses RFC-style tab-separated text as spreadsheets place it on the
// clipboard: fields separated by '\t', rows separated by '\r\n', '\n', or '\r', quoted
// fields supporting embedded tabs, embedded newlines (with '\r\n' normalized to '\n'),
// escaped double quotes (""), and ragged rows with varying column counts. A single trailing
// line break terminates the last row without adding an extra empty row.
func ParseDataTableTSV(text string) ([][]string, error) {
	text = strings.TrimPrefix(text, "\xef\xbb\xbf")
	if text == "" {
		return nil, nil
	}

	var rows [][]string
	i := 0
	n := len(text)
	for i < n {
		rowNum := len(rows) + 1
		var row []string
		for {
			colNum := len(row) + 1
			var field strings.Builder
			if i < n && text[i] == '"' {
				// Quoted field: advance past opening quote.
				i++
				closed := false
				for i < n {
					ch := text[i]
					if ch == '"' {
						if i+1 < n && text[i+1] == '"' {
							field.WriteByte('"')
							i += 2
							continue
						}
						i++
						closed = true
						break
					}
					if ch == '\r' {
						if i+1 < n && text[i+1] == '\n' {
							i += 2
						} else {
							i++
						}
						field.WriteByte('\n')
						continue
					}
					field.WriteByte(ch)
					i++
				}
				if !closed {
					return nil, fmt.Errorf("editor: invalid TSV at row %d, column %d: unterminated quoted field", rowNum, colNum)
				}
				if i < n && text[i] != '\t' && text[i] != '\n' && text[i] != '\r' {
					return nil, fmt.Errorf("editor: invalid TSV at row %d, column %d: unexpected character %q after closing quote", rowNum, colNum, text[i])
				}
			} else {
				// Unquoted field: read until tab, line break, or EOF.
				start := i
				for i < n && text[i] != '\t' && text[i] != '\n' && text[i] != '\r' {
					i++
				}
				field.WriteString(text[start:i])
			}
			row = append(row, field.String())

			if i >= n {
				break
			}
			if text[i] == '\t' {
				i++
				continue
			}
			if text[i] == '\r' {
				if i+1 < n && text[i+1] == '\n' {
					i += 2
				} else {
					i++
				}
				break
			}
			if text[i] == '\n' {
				i++
				break
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// FormatDataTableTSV encodes rows as RFC-style tab-separated text suitable for pasting into
// spreadsheets, quoting any field that contains a tab, newline, carriage return, or quote.
func FormatDataTableTSV(rows [][]string) string {
	if len(rows) == 0 {
		return ""
	}
	var b strings.Builder
	for r, row := range rows {
		if r > 0 {
			b.WriteByte('\n')
		}
		for c, cell := range row {
			if c > 0 {
				b.WriteByte('\t')
			}
			if strings.ContainsAny(cell, "\t\n\r\"") {
				b.WriteByte('"')
				b.WriteString(strings.ReplaceAll(cell, `"`, `""`))
				b.WriteByte('"')
			} else {
				b.WriteString(cell)
			}
		}
	}
	return b.String()
}

// DataTableSelectedCell returns the active selected cell (0-based document row and column name)
// in the open data table, or (-1, "", false) when no cell is selected.
func (e *Editor) DataTableSelectedCell() (int, string, bool) {
	if e == nil || e.table == nil || e.table.doc == nil {
		return -1, "", false
	}
	if e.table.selectedRow < 0 || e.table.selectedRow >= e.table.doc.RowCount() {
		return -1, "", false
	}
	if e.table.selectedCol == "" {
		return -1, "", false
	}
	for _, c := range e.DataTableColumns() {
		if c.Name == e.table.selectedCol {
			return e.table.selectedRow, e.table.selectedCol, true
		}
	}
	return -1, "", false
}

// SetDataTableSelectedCell selects the cell at 0-based document row and column col in the
// open data table and clears any multi-cell range selection.
func (e *Editor) SetDataTableSelectedCell(row int, col string) {
	if e == nil || e.table == nil || e.table.doc == nil {
		return
	}
	if row < 0 || row >= e.table.doc.RowCount() || col == "" {
		return
	}
	validCol := false
	for _, c := range e.DataTableColumns() {
		if c.Name == col {
			validCol = true
			break
		}
	}
	if !validCol {
		return
	}
	if e.table.selectedRow == row && e.table.selectedCol == col && e.table.selection == nil {
		return
	}
	e.table.selectedRow = row
	e.table.selectedCol = col
	e.table.selection = nil
	e.notify()
}

// DataTableSelection returns the active rectangular selection in the open data table, if any.
func (e *Editor) DataTableSelection() (DataTableRange, bool) {
	if e == nil || e.table == nil || e.table.selection == nil {
		return DataTableRange{}, false
	}
	return *e.table.selection, true
}

// SetDataTableSelection sets the active rectangular cell range in the open data table,
// normalizing bounds and anchoring the selected cell at the range's top-left corner.
func (e *Editor) SetDataTableSelection(r DataTableRange) {
	if e == nil || e.table == nil || e.table.doc == nil {
		return
	}
	viewRows := e.DataTableViewRows()
	cols := e.DataTableColumns()
	if len(viewRows) == 0 || len(cols) == 0 {
		e.table.selection = nil
		return
	}
	if r.StartRow > r.EndRow {
		r.StartRow, r.EndRow = r.EndRow, r.StartRow
	}
	if r.StartCol > r.EndCol {
		r.StartCol, r.EndCol = r.EndCol, r.StartCol
	}
	r.StartRow = max(0, min(r.StartRow, len(viewRows)-1))
	r.EndRow = max(0, min(r.EndRow, len(viewRows)-1))
	r.StartCol = max(0, min(r.StartCol, len(cols)-1))
	r.EndCol = max(0, min(r.EndCol, len(cols)-1))

	cp := r
	e.table.selection = &cp
	e.table.selectedRow = viewRows[r.StartRow]
	e.table.selectedCol = cols[r.StartCol].Name
	e.notify()
}

// ClearDataTableSelection clears any active rectangular cell selection in the open data table.
func (e *Editor) ClearDataTableSelection() {
	if e == nil || e.table == nil || e.table.selection == nil {
		return
	}
	e.table.selection = nil
	e.notify()
}

// DataTableSelectionTSV formats the current selection as RFC-style TSV:
// the active DataTableRange when set, else the selected cell, else the selected row,
// else all visible rows and columns of the open data table.
func (e *Editor) DataTableSelectionTSV() (string, error) {
	if e == nil || e.table == nil || e.table.doc == nil {
		return "", ErrNoDataTable
	}
	doc := e.table.doc
	cols := e.DataTableColumns()
	viewRows := e.DataTableViewRows()
	if len(cols) == 0 || len(viewRows) == 0 {
		return "", nil
	}

	cellText := func(docRow int, colName string) string {
		if v, ok := doc.Cell(docRow, colName); ok {
			return v.Display()
		}
		return ""
	}

	if sel, ok := e.DataTableSelection(); ok {
		startR := max(0, min(sel.StartRow, len(viewRows)-1))
		endR := max(startR, min(sel.EndRow, len(viewRows)-1))
		startC := max(0, min(sel.StartCol, len(cols)-1))
		endC := max(startC, min(sel.EndCol, len(cols)-1))
		grid := make([][]string, 0, endR-startR+1)
		for r := startR; r <= endR; r++ {
			docRow := viewRows[r]
			row := make([]string, 0, endC-startC+1)
			for c := startC; c <= endC; c++ {
				row = append(row, cellText(docRow, cols[c].Name))
			}
			grid = append(grid, row)
		}
		return FormatDataTableTSV(grid), nil
	}

	if row, col, ok := e.DataTableSelectedCell(); ok {
		return FormatDataTableTSV([][]string{{cellText(row, col)}}), nil
	}

	if row := e.DataTableSelectedRow(); row >= 0 {
		out := make([]string, len(cols))
		for c, col := range cols {
			out[c] = cellText(row, col.Name)
		}
		return FormatDataTableTSV([][]string{out}), nil
	}

	grid := make([][]string, len(viewRows))
	for r, docRow := range viewRows {
		out := make([]string, len(cols))
		for c, col := range cols {
			out[c] = cellText(docRow, col.Name)
		}
		grid[r] = out
	}
	return FormatDataTableTSV(grid), nil
}

// CopyDataTableTSV formats the current data table selection as TSV and writes it to the
// clipboard (using WriteClipboard when set, or the attached UI scope).
func (e *Editor) CopyDataTableTSV() (string, error) {
	tsv, err := e.DataTableSelectionTSV()
	if err != nil {
		return "", err
	}
	e.writeClipboard(tsv)
	e.Status = "Copied data table TSV"
	e.notify()
	return tsv, nil
}

// DataTablePastePreview returns a copy of the pending TSV paste preview, if one is open.
func (e *Editor) DataTablePastePreview() (DataTablePastePreview, bool) {
	if e == nil || e.table == nil || e.table.pastePreview == nil {
		return DataTablePastePreview{}, false
	}
	return e.table.pastePreview.preview.clone(), true
}

// CancelDataTablePaste dismisses any pending TSV paste preview without modifying the table.
func (e *Editor) CancelDataTablePaste() {
	if e == nil || e.table == nil || e.table.pastePreview == nil {
		return
	}
	e.table.pastePreview = nil
	e.table.lastErr = nil
	e.notify()
}

// PreviewDataTablePasteAt previews pasting tsv anchored at 0-based document row (or
// doc.RowCount() to append at the end) and column col.
func (e *Editor) PreviewDataTablePasteAt(row int, col, tsv string) (DataTablePastePreview, error) {
	if e == nil {
		return DataTablePastePreview{}, ErrNoDataTable
	}
	if e.playing {
		return DataTablePastePreview{}, ErrPlaying
	}
	if e.table == nil || e.table.doc == nil {
		return DataTablePastePreview{}, ErrNoDataTable
	}
	return e.previewDataTablePaste(row, col, tsv)
}

// PreviewDataTablePasteTSV parses tsv and builds a paste preview anchored at the currently
// selected cell (or row 0, first column when no cell is selected). Each cell is parsed via
// RowType.ParseCellText when a row type is registered, or the table's inferred column kind
// otherwise. Invalid cells are recorded on the preview and refuse ApplyDataTablePaste.
func (e *Editor) PreviewDataTablePasteTSV(tsv string) (DataTablePastePreview, error) {
	if e == nil {
		return DataTablePastePreview{}, ErrNoDataTable
	}
	if e.playing {
		return DataTablePastePreview{}, ErrPlaying
	}
	if e.table == nil || e.table.doc == nil {
		return DataTablePastePreview{}, ErrNoDataTable
	}
	anchorRow := -1
	anchorCol := ""
	if r, c, ok := e.DataTableSelectedCell(); ok {
		anchorRow, anchorCol = r, c
	} else if r := e.DataTableSelectedRow(); r >= 0 {
		anchorRow = r
	} else if viewRows := e.DataTableViewRows(); len(viewRows) > 0 {
		anchorRow = viewRows[0]
	} else {
		anchorRow = e.table.doc.RowCount()
	}
	return e.previewDataTablePaste(anchorRow, anchorCol, tsv)
}

// PasteDataTableFromClipboard reads text from the clipboard (via ReadClipboard or the
// attached UI scope) and opens a TSV paste preview anchored at the selected cell.
func (e *Editor) PasteDataTableFromClipboard() (DataTablePastePreview, error) {
	if e == nil {
		return DataTablePastePreview{}, ErrNoDataTable
	}
	if e.playing {
		return DataTablePastePreview{}, ErrPlaying
	}
	if e.table == nil || e.table.doc == nil {
		return DataTablePastePreview{}, ErrNoDataTable
	}
	var (
		preview DataTablePastePreview
		outErr  error
		gotSync bool
	)
	e.readClipboard(func(text string) {
		gotSync = true
		preview, outErr = e.PreviewDataTablePasteTSV(text)
	})
	if !gotSync {
		return DataTablePastePreview{}, nil
	}
	return preview, outErr
}

func (e *Editor) previewDataTablePaste(anchorRow int, anchorCol, tsv string) (DataTablePastePreview, error) {
	if e.table.rpg != nil {
		err := errors.New("editor: TSV paste is not supported on projected RPG database tables")
		e.failDataTable(err)
		return DataTablePastePreview{}, err
	}
	doc := e.table.doc
	cols := e.DataTableColumns()
	if len(cols) == 0 {
		err := errors.New("editor: data table has no columns to paste into")
		e.failDataTable(err)
		return DataTablePastePreview{}, err
	}

	tsvRows, err := ParseDataTableTSV(tsv)
	if err != nil {
		e.failDataTable(err)
		return DataTablePastePreview{}, err
	}
	if len(tsvRows) == 0 {
		err := errors.New("editor: clipboard has no TSV rows to paste")
		e.failDataTable(err)
		return DataTablePastePreview{}, err
	}

	anchorColIdx := 0
	if anchorCol != "" {
		found := false
		for i, c := range cols {
			if c.Name == anchorCol {
				anchorColIdx = i
				found = true
				break
			}
		}
		if !found {
			err := fmt.Errorf("editor: unknown data table column %q", anchorCol)
			e.failDataTable(err)
			return DataTablePastePreview{}, err
		}
	} else {
		anchorCol = cols[0].Name
	}

	if anchorRow < 0 || anchorRow > doc.RowCount() {
		err := fmt.Errorf("editor: table row %d out of range [0, %d]", anchorRow, doc.RowCount())
		e.failDataTable(err)
		return DataTablePastePreview{}, err
	}

	viewRows := e.DataTableViewRows()
	useViewOrder := false
	viewStart := len(viewRows)
	if anchorRow < doc.RowCount() {
		for idx, vr := range viewRows {
			if vr == anchorRow {
				viewStart = idx
				useViewOrder = true
				break
			}
		}
	}

	maxCols := 0
	for _, r := range tsvRows {
		if len(r) > maxCols {
			maxCols = len(r)
		}
	}

	preview := DataTablePastePreview{
		AnchorRow:      anchorRow,
		AnchorCol:      anchorCol,
		AnchorColIndex: anchorColIdx,
		RowCount:       len(tsvRows),
		ColCount:       maxCols,
	}

	type rowPlan struct {
		docRow   int
		addedRow bool
		cells    []int // indices into preview.Cells
	}
	plans := make([]rowPlan, len(tsvRows))
	rt := e.table.rowType
	addedSoFar := 0

	for r, tsvRow := range tsvRows {
		var (
			targetDocRow int
			addedRow     bool
		)
		if anchorRow == doc.RowCount() {
			targetDocRow = doc.RowCount() + addedSoFar
			addedRow = true
			addedSoFar++
		} else if useViewOrder {
			if viewStart+r < len(viewRows) {
				targetDocRow = viewRows[viewStart+r]
			} else {
				targetDocRow = doc.RowCount() + addedSoFar
				addedRow = true
				addedSoFar++
			}
		} else {
			if anchorRow+r < doc.RowCount() {
				targetDocRow = anchorRow + r
			} else {
				targetDocRow = doc.RowCount() + addedSoFar
				addedRow = true
				addedSoFar++
			}
		}

		if addedRow {
			preview.AddedRows++
		} else {
			preview.UpdatedRows++
		}

		plan := rowPlan{docRow: targetDocRow, addedRow: addedRow}
		for c, raw := range tsvRow {
			colIdx := anchorColIdx + c
			if colIdx >= len(cols) {
				ce := &datatable.CellError{
					File:  e.table.path,
					Row:   targetDocRow + 1,
					Field: fmt.Sprintf("column %d", colIdx+1),
					Value: raw,
					Err:   fmt.Errorf("paste exceeds table width (%d columns)", len(cols)),
				}
				plan.cells = append(plan.cells, len(preview.Cells))
				preview.Cells = append(preview.Cells, DataTablePasteCell{
					DocRow:   targetDocRow,
					ColIndex: -1,
					Raw:      raw,
					AddedRow: addedRow,
					Err:      ce,
				})
				continue
			}

			col := cols[colIdx]
			before := ""
			if !addedRow {
				if v, ok := doc.Cell(targetDocRow, col.Name); ok {
					before = v.Display()
				}
			}

			val, cellErr := e.parseDataTablePasteCell(doc, rt, targetDocRow, addedRow, col, raw)
			plan.cells = append(plan.cells, len(preview.Cells))
			preview.Cells = append(preview.Cells, DataTablePasteCell{
				DocRow:   targetDocRow,
				ColIndex: colIdx,
				Col:      col.Name,
				Raw:      raw,
				Before:   before,
				Value:    val,
				AddedRow: addedRow,
				Err:      cellErr,
			})
		}
		plans[r] = plan
	}

	var nextDoc *datatable.Document
	if preview.Valid() {
		candidate := doc.Clone()
		var buildErr error
		for _, plan := range plans {
			if plan.addedRow {
				pastedByCol := make(map[string]datatable.Value, len(plan.cells))
				for _, ci := range plan.cells {
					cell := preview.Cells[ci]
					pastedByCol[cell.Col] = cell.Value
				}
				rowCells := make([]datatable.Cell, 0, len(cols))
				for _, c := range cols {
					if v, ok := pastedByCol[c.Name]; ok {
						rowCells = append(rowCells, datatable.Cell{Key: c.Name, Value: v})
						continue
					}
					val := datatable.ZeroValue(c.Kind)
					if rt != nil {
						if spec, ok := rt.Column(c.Name); ok {
							if spec.Nullable {
								val = datatable.NullValue()
							} else if spec.Key {
								val = nextUniqueDefaultKey(candidate, rt, spec)
							}
						}
					}
					rowCells = append(rowCells, datatable.Cell{Key: c.Name, Value: val})
				}
				if _, err := candidate.AppendRow(rowCells...); err != nil {
					buildErr = err
					break
				}
			} else {
				for _, ci := range plan.cells {
					cell := preview.Cells[ci]
					if err := candidate.SetCell(plan.docRow, cell.Col, cell.Value); err != nil {
						buildErr = err
						break
					}
				}
				if buildErr != nil {
					break
				}
			}
		}

		if buildErr != nil {
			attachPasteError(&preview, buildErr)
		} else if rt != nil {
			for _, plan := range plans {
				if err := rt.ValidateRow(e.table.path, plan.docRow, candidate.Row(plan.docRow)); err != nil {
					attachPasteError(&preview, err)
				}
			}
			if preview.Valid() {
				if err := rt.ValidateDocument(e.table.path, candidate); err != nil {
					attachPasteError(&preview, err)
				}
			}
		}
		if preview.Valid() {
			nextDoc = candidate
		}
	}

	e.table.pastePreview = &pendingDataTablePaste{
		preview: preview,
		nextDoc: nextDoc,
	}
	if !preview.Valid() {
		e.table.lastErr = preview.firstError()
	} else {
		e.table.lastErr = nil
	}
	e.notify()
	return preview.clone(), nil
}

func (e *Editor) parseDataTablePasteCell(doc *datatable.Document, rt *datatable.RowType, docRow int, addedRow bool, col DataTableColumn, raw string) (datatable.Value, error) {
	if rt != nil {
		return rt.ParseCellText(e.table.path, docRow, col.Name, raw)
	}
	kind := col.Kind
	if !addedRow {
		if existing, ok := doc.Cell(docRow, col.Name); ok && existing.Kind != datatable.KindNull {
			kind = existing.Kind
		}
	}
	if kind == datatable.KindNull {
		return datatable.InferValue(raw), nil
	}
	val, err := datatable.ParseValue(kind, raw)
	if err != nil {
		return datatable.Value{}, &datatable.CellError{
			File:  e.table.path,
			Row:   docRow + 1,
			Field: col.Name,
			Value: raw,
			Err:   err,
		}
	}
	return val, nil
}

func attachPasteError(preview *DataTablePastePreview, err error) {
	var ce *datatable.CellError
	if errors.As(err, &ce) {
		for i := range preview.Cells {
			c := &preview.Cells[i]
			if c.Err == nil && c.DocRow+1 == ce.Row && strings.EqualFold(c.Col, ce.Field) {
				c.Err = err
				return
			}
		}
	}
	preview.RowErrors = append(preview.RowErrors, err)
}

// ApplyDataTablePaste applies the pending TSV paste preview to the open data table as a
// single undo step (one swapDataTableCmd). It refuses while any cell or row validation error
// is present, leaving the document unchanged.
func (e *Editor) ApplyDataTablePaste() error {
	if e == nil {
		return ErrNoDataTable
	}
	if e.playing {
		return ErrPlaying
	}
	if e.table == nil || e.table.doc == nil {
		return ErrNoDataTable
	}
	p := e.table.pastePreview
	if p == nil {
		return errors.New("editor: no data table paste preview")
	}
	if !p.preview.Valid() || p.nextDoc == nil {
		err := p.preview.firstError()
		if err == nil {
			err = errors.New("editor: data table paste contains invalid cells")
		}
		e.failDataTable(err)
		return err
	}

	before := e.table.clone()
	after := e.table.clone()
	after.doc = p.nextDoc.Clone()
	after.lastErr = nil
	after.pastePreview = nil
	after.renameOffer = nil

	label := fmt.Sprintf("Paste %d×%d table cells", p.preview.RowCount, p.preview.ColCount)
	e.History.Execute(&swapDataTableCmd{
		ed:     e,
		label:  label,
		before: before,
		after:  after,
	})
	return nil
}
