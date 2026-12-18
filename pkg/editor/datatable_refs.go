package editor

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/projectwalk"
	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
)

// DataTableRefTarget identifies one row in a data table referenced by a `ref=<table>` column.
type DataTableRefTarget struct {
	Key    string
	File   string
	Row    int
	KeyCol string
}

// DataTableKeyRenameOffer describes cross-table references that can be rewritten after
// renaming a primary key cell in the open data table.
type DataTableKeyRenameOffer struct {
	TableName string
	KeyCol    string
	Row       int
	OldKey    string
	NewKey    string
	RefCount  int
	Files     []string
}

type pendingKeyRename struct {
	offer        DataTableKeyRenameOffer
	cmd          *dataTableEditCmd
	beforeDoc    *datatable.Document
	afterDoc     *datatable.Document
	openPath     string
	openFromDisk bool
	keyKind      datatable.ValueKind
}

type scannedDataTable struct {
	rel       string
	abs       string
	tableName string
	rowType   *datatable.RowType
	isOpen    bool
}

// DataTableSelectedRow returns the 0-based highlighted/jumped row index in the open data table,
// or -1 when no row is selected.
func (e *Editor) DataTableSelectedRow() int {
	if e == nil || e.table == nil || e.table.doc == nil {
		return -1
	}
	if e.table.selectedRow < 0 || e.table.selectedRow >= e.table.doc.RowCount() {
		return -1
	}
	return e.table.selectedRow
}

// SetDataTableSelectedRow highlights row (0-based, or -1 to clear) in the open data table.
func (e *Editor) SetDataTableSelectedRow(row int) {
	if e == nil || e.table == nil || e.table.doc == nil {
		return
	}
	if row < 0 || row >= e.table.doc.RowCount() {
		row = -1
	}
	if e.table.selectedRow == row && e.table.selectedCol == "" && e.table.selection == nil {
		return
	}
	e.table.selectedRow = row
	e.table.selectedCol = ""
	e.table.selection = nil
	e.notify()
}

// DataTableRefTargets returns every addressable primary-key row in tables matching refTable
// across the open project (or the open table itself when editing in memory).
func (e *Editor) DataTableRefTargets(refTable string) []DataTableRefTarget {
	if e == nil || refTable == "" || e.tableTypes == nil {
		return nil
	}
	tables := e.scanRegisteredDataTables()
	var targets []DataTableRefTarget
	for _, tbl := range tables {
		if tbl.tableName != refTable || tbl.rowType == nil {
			continue
		}
		keySpec, ok := tbl.rowType.KeyColumn()
		if !ok {
			continue
		}
		doc := e.loadScannedTableDoc(tbl)
		if doc == nil {
			continue
		}
		for i := range doc.RowCount() {
			keyText := rowKeyDisplay(doc.Row(i), tbl.rowType, keySpec)
			targets = append(targets, DataTableRefTarget{
				Key:    keyText,
				File:   tbl.rel,
				Row:    i,
				KeyCol: keySpec.Name,
			})
		}
	}
	return targets
}

// JumpToDataTableRef opens the target data table (if needed) and highlights the row whose
// primary key matches key in refTable.
func (e *Editor) JumpToDataTableRef(refTable, key string) error {
	if e.playing {
		return ErrPlaying
	}
	if refTable == "" || strings.TrimSpace(key) == "" {
		return errors.New("editor: reference target and key must not be empty")
	}
	targets := e.DataTableRefTargets(refTable)
	var match *DataTableRefTarget
	for i := range targets {
		if targets[i].Key == key {
			match = &targets[i]
			break
		}
	}
	if match == nil {
		err := fmt.Errorf("editor: referenced key %q not found in table %q", key, refTable)
		e.failDataTable(err)
		return err
	}

	openRel := ""
	if e.table != nil {
		openRel = e.dataTableMatchPath(e.table.path)
	}
	if e.table == nil || openRel != match.File {
		if e.Project == nil || e.ProjectPath == "" {
			err := fmt.Errorf("editor: cannot open referenced table %s without an open project", match.File)
			e.failDataTable(err)
			return err
		}
		if err := e.OpenDataTableProjectFile(match.File); err != nil {
			e.failDataTable(err)
			return err
		}
		if swap, ok := e.History.topUndoCommand().(*swapDataTableCmd); ok && swap.after != nil {
			swap.after.selectedRow = match.Row
		}
	}
	if e.table == nil || e.table.doc == nil {
		return ErrNoDataTable
	}
	if strings.TrimSpace(e.table.filter) != "" && !slices.Contains(e.DataTableViewRows(), match.Row) {
		e.table.filter = ""
	}
	e.table.selectedRow = match.Row
	e.table.lastErr = nil
	e.Status = fmt.Sprintf("Jumped to %s row %d (%s)", match.File, match.Row+1, key)
	e.notify()
	return nil
}

// AppendDataTableListRef appends key to the list reference cell at (row, col) if it is not
// already present, committing the edit through SetDataTableCell.
func (e *Editor) AppendDataTableListRef(row int, col, key string) error {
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
	elemKind := datatable.KindString
	if e.table.rowType != nil {
		if spec, ok := e.table.rowType.Column(col); ok && spec.ElemKind != datatable.KindNull {
			elemKind = spec.ElemKind
		}
	}
	elemVal, err := datatable.ParseValue(elemKind, key)
	if err != nil {
		e.failDataTable(err)
		return err
	}
	var items []datatable.Value
	if existing, ok := e.table.doc.Cell(row, col); ok && existing.Kind == datatable.KindList {
		items = make([]datatable.Value, 0, len(existing.List)+1)
		for _, item := range existing.List {
			if valueMatchesKey(item, elemKind, key) {
				return nil
			}
			items = append(items, item.Clone())
		}
	}
	items = append(items, elemVal)
	return e.SetDataTableCell(row, col, datatable.ListValue(items...))
}

// DataTableKeyRenameOffer returns the pending offer to rewrite references after a primary key
// edit in the open data table, if any references exist.
func (e *Editor) DataTableKeyRenameOffer() (DataTableKeyRenameOffer, bool) {
	if e == nil || e.table == nil || e.table.renameOffer == nil {
		return DataTableKeyRenameOffer{}, false
	}
	cp := e.table.renameOffer.offer
	cp.Files = slices.Clone(cp.Files)
	return cp, true
}

// DismissDataTableKeyRenameOffer hides the pending key-rename reference rewrite banner.
func (e *Editor) DismissDataTableKeyRenameOffer() {
	if e == nil || e.table == nil || e.table.renameOffer == nil {
		return
	}
	e.table.renameOffer = nil
	e.notify()
}

// ApplyDataTableKeyRenameRefs rewrites every reference matching the pending key rename across
// the open table and all registered referencing tables in the project, collapsing the key edit
// and all reference updates into a single undo step.
func (e *Editor) ApplyDataTableKeyRenameRefs() error {
	if e.playing {
		return ErrPlaying
	}
	if e.table == nil || e.table.doc == nil {
		return ErrNoDataTable
	}
	pending := e.table.renameOffer
	if pending == nil {
		return errors.New("editor: no pending data table key rename offer")
	}
	cmd, err := e.buildKeyRenameCmd(pending.beforeDoc, pending.afterDoc, pending.openPath, pending.openFromDisk, pending.offer.TableName, pending.keyKind, pending.offer.OldKey, pending.offer.NewKey)
	if err != nil {
		e.failDataTable(err)
		return err
	}
	if err := e.History.replaceLastCommand(pending.cmd, cmd); err != nil {
		e.failDataTable(err)
		return err
	}
	return nil
}

// RenameDataTableKey renames the primary key of row (0-based) to newKey. When rewriteRefs is
// true, every scalar and list reference pointing to the old key across the open table and all
// registered referencing tables in the project is rewritten in one undo step. When rewriteRefs
// is false, only the key cell changes and a pending DataTableKeyRenameOffer is populated if
// references exist.
func (e *Editor) RenameDataTableKey(row int, newKey string, rewriteRefs bool) error {
	if e.playing {
		return ErrPlaying
	}
	if e.table == nil || e.table.doc == nil {
		return ErrNoDataTable
	}
	if e.table.rowType == nil {
		return errors.New("editor: open data table has no registered row type")
	}
	keySpec, ok := e.table.rowType.KeyColumn()
	if !ok {
		return errors.New("editor: open data table has no primary key column")
	}
	if row < 0 || row >= e.table.doc.RowCount() {
		err := fmt.Errorf("editor: table row %d out of range [0, %d)", row, e.table.doc.RowCount())
		e.failDataTable(err)
		return err
	}
	cellKey := rowActualCellKey(e.table.doc.Row(row), e.table.rowType, keySpec.Name)
	if !rewriteRefs {
		return e.SetDataTableCellText(row, cellKey, newKey)
	}
	val, err := e.table.rowType.ParseCellText(e.table.path, row, cellKey, newKey)
	if err != nil {
		e.failDataTable(err)
		return err
	}
	beforeDoc := e.table.doc.Clone()
	oldKey := rowKeyDisplay(beforeDoc.Row(row), e.table.rowType, keySpec)
	nextDoc := beforeDoc.Clone()
	if err := nextDoc.SetCell(row, cellKey, val); err != nil {
		e.failDataTable(err)
		return err
	}
	if err := e.table.rowType.ValidateRow(e.table.path, row, nextDoc.Row(row)); err != nil {
		e.failDataTable(err)
		return err
	}
	if err := e.table.rowType.ValidateDocument(e.table.path, nextDoc); err != nil {
		e.failDataTable(err)
		return err
	}
	newKeyDisplay := val.Display()
	if oldKey == newKeyDisplay {
		if e.table.lastErr != nil {
			e.table.lastErr = nil
			e.notify()
		}
		return nil
	}
	tableName := ""
	if e.tableTypes != nil {
		tableName = e.tableTypes.TableName(e.dataTableMatchPath(e.table.path))
	}
	cmd, err := e.buildKeyRenameCmd(beforeDoc, nextDoc, e.table.path, e.table.fromDisk, tableName, keySpec.Kind, oldKey, newKeyDisplay)
	if err != nil {
		e.failDataTable(err)
		return err
	}
	if err := e.History.execute(cmd); err != nil {
		e.failDataTable(err)
		return err
	}
	return nil
}

func (e *Editor) keyEditBefore(row int, col string) (string, bool, datatable.ColumnSpec) {
	if e == nil || e.table == nil || e.table.doc == nil || e.table.rowType == nil {
		return "", false, datatable.ColumnSpec{}
	}
	keySpec, hasKey := e.table.rowType.KeyColumn()
	if !hasKey {
		return "", false, datatable.ColumnSpec{}
	}
	spec, ok := e.table.rowType.Column(col)
	if !ok || !spec.Key {
		return "", false, datatable.ColumnSpec{}
	}
	return rowKeyDisplay(e.table.doc.Row(row), e.table.rowType, keySpec), true, keySpec
}

func (e *Editor) prepareKeyRenameOffer(cmd *dataTableEditCmd, beforeDoc, afterDoc *datatable.Document, row int, keySpec datatable.ColumnSpec, oldKey, newKey string) {
	if e == nil || e.table == nil || e.tableTypes == nil {
		return
	}
	openRel := e.dataTableMatchPath(e.table.path)
	tableName := e.tableTypes.TableName(openRel)
	if tableName == "" {
		return
	}
	tables := e.scanRegisteredDataTables()
	totalRefs := 0
	var files []string
	for _, tbl := range tables {
		if !rowTypeRefsTable(tbl.rowType, tableName) {
			continue
		}
		var doc *datatable.Document
		if tbl.isOpen {
			doc = afterDoc.Clone()
		} else {
			doc = e.loadScannedTableDoc(tbl)
		}
		if doc == nil {
			continue
		}
		count, err := rewriteDocumentRefs(doc, tbl.rowType, tbl.rel, tableName, keySpec.Kind, oldKey, newKey)
		if err != nil || count == 0 {
			continue
		}
		totalRefs += count
		files = append(files, tbl.rel)
	}
	if totalRefs == 0 {
		return
	}
	e.table.renameOffer = &pendingKeyRename{
		offer: DataTableKeyRenameOffer{
			TableName: tableName,
			KeyCol:    keySpec.Name,
			Row:       row,
			OldKey:    oldKey,
			NewKey:    newKey,
			RefCount:  totalRefs,
			Files:     files,
		},
		cmd:          cmd,
		beforeDoc:    beforeDoc.Clone(),
		afterDoc:     afterDoc.Clone(),
		openPath:     e.table.path,
		openFromDisk: e.table.fromDisk,
		keyKind:      keySpec.Kind,
	}
	e.notify()
}

type renamedRefFile struct {
	rel         string
	abs         string
	beforeBytes []byte
	afterBytes  []byte
	isOpenTable bool
}

func (e *Editor) buildKeyRenameCmd(beforeDoc, renamedDoc *datatable.Document, openPath string, openFromDisk bool, tableName string, keyKind datatable.ValueKind, oldKey, newKey string) (*dataTableKeyRenameCmd, error) {
	afterOpen := renamedDoc.Clone()
	var fileUpdates []renamedRefFile
	totalRefs := 0

	if tableName != "" && e.tableTypes != nil {
		tables := e.scanRegisteredDataTables()
		for _, tbl := range tables {
			if !rowTypeRefsTable(tbl.rowType, tableName) {
				continue
			}
			if tbl.isOpen {
				count, err := rewriteDocumentRefs(afterOpen, tbl.rowType, tbl.rel, tableName, keyKind, oldKey, newKey)
				if err != nil {
					return nil, err
				}
				totalRefs += count
				continue
			}
			beforeRaw, err := os.ReadFile(tbl.abs)
			if err != nil {
				return nil, err
			}
			doc, err := datatable.ParseDocument(tbl.abs, beforeRaw)
			if err != nil {
				return nil, err
			}
			count, err := rewriteDocumentRefs(doc, tbl.rowType, tbl.rel, tableName, keyKind, oldKey, newKey)
			if err != nil {
				return nil, err
			}
			if count == 0 {
				continue
			}
			if e.AgentMutating() {
				if dom, ok := e.CheckYouOnlyTarget(tbl.rel); ok {
					return nil, fmt.Errorf("editor: refused (You only): %s is protected under %s and cannot be written by the agent", tbl.rel, dom.DisplayName())
				}
			}
			afterRaw, err := doc.Marshal()
			if err != nil {
				return nil, err
			}
			if bytes.Equal(beforeRaw, afterRaw) {
				continue
			}
			totalRefs += count
			fileUpdates = append(fileUpdates, renamedRefFile{
				rel:         tbl.rel,
				abs:         tbl.abs,
				beforeBytes: beforeRaw,
				afterBytes:  afterRaw,
			})
		}
	}

	beforeSaved := slices.Clone(e.tableSaved)
	if openFromDisk && openPath != "" {
		openRel := e.dataTableMatchPath(openPath)
		if e.AgentMutating() {
			if dom, ok := e.CheckYouOnlyTarget(openRel); ok {
				return nil, fmt.Errorf("editor: refused (You only): %s is protected under %s and cannot be written by the agent", openRel, dom.DisplayName())
			}
		}
		beforeDisk, err := os.ReadFile(openPath)
		if err != nil {
			return nil, err
		}
		afterOpenBytes, err := afterOpen.Marshal()
		if err != nil {
			return nil, err
		}
		if bytes.Equal(beforeDisk, afterOpenBytes) {
			// If the user already saved the renamed open table before accepting the
			// rewrite offer, use the pre-rename document bytes for Undo so both the
			// key table and referencing tables revert together on disk.
			if preRenameBytes, err := beforeDoc.Marshal(); err == nil && !bytes.Equal(preRenameBytes, afterOpenBytes) {
				beforeDisk = preRenameBytes
				beforeSaved = slices.Clone(preRenameBytes)
			}
		}
		if !bytes.Equal(beforeDisk, afterOpenBytes) {
			fileUpdates = append([]renamedRefFile{{
				rel:         openRel,
				abs:         openPath,
				beforeBytes: beforeDisk,
				afterBytes:  afterOpenBytes,
				isOpenTable: true,
			}}, fileUpdates...)
		}
	}

	return &dataTableKeyRenameCmd{
		ed:          e,
		label:       fmt.Sprintf("Rename key %q to %q (%d refs)", oldKey, newKey, totalRefs),
		openPath:    openPath,
		beforeDoc:   beforeDoc.Clone(),
		afterDoc:    afterOpen,
		beforeSaved: beforeSaved,
		files:       fileUpdates,
	}, nil
}

type dataTableKeyRenameCmd struct {
	ed          *Editor
	label       string
	openPath    string
	beforeDoc   *datatable.Document
	afterDoc    *datatable.Document
	beforeSaved []byte
	files       []renamedRefFile
}

func (c *dataTableKeyRenameCmd) Label() string { return c.label }
func (c *dataTableKeyRenameCmd) Do()           { c.ed.report(c.do()) }
func (c *dataTableKeyRenameCmd) Undo()         { c.ed.report(c.undo()) }

func (c *dataTableKeyRenameCmd) TouchedFiles() []string {
	out := make([]string, 0, len(c.files))
	for _, f := range c.files {
		out = append(out, f.rel)
	}
	return out
}

func (c *dataTableKeyRenameCmd) do() error {
	written := 0
	for _, f := range c.files {
		if err := writeFileAtomic(f.abs, f.afterBytes); err != nil {
			for i := written - 1; i >= 0; i-- {
				_ = writeFileAtomic(c.files[i].abs, c.files[i].beforeBytes)
			}
			return err
		}
		written++
	}
	if c.ed.table != nil && c.ed.table.path == c.openPath {
		c.ed.table.doc = c.afterDoc.Clone()
		c.ed.table.lastErr = nil
		c.ed.table.renameOffer = nil
		for _, f := range c.files {
			if f.isOpenTable {
				c.ed.tableSaved = slices.Clone(f.afterBytes)
				break
			}
		}
	}
	if len(c.files) > 0 {
		c.ed.filesRev++
		c.ed.invalidateProjectIndex()
	}
	c.ed.Status = c.label
	return nil
}

func (c *dataTableKeyRenameCmd) undo() error {
	restored := 0
	for _, f := range c.files {
		if err := writeFileAtomic(f.abs, f.beforeBytes); err != nil {
			for i := restored - 1; i >= 0; i-- {
				_ = writeFileAtomic(c.files[i].abs, c.files[i].afterBytes)
			}
			return err
		}
		restored++
	}
	if c.ed.table != nil && c.ed.table.path == c.openPath {
		c.ed.table.doc = c.beforeDoc.Clone()
		c.ed.table.lastErr = nil
		c.ed.table.renameOffer = nil
		c.ed.tableSaved = slices.Clone(c.beforeSaved)
	}
	if len(c.files) > 0 {
		c.ed.filesRev++
		c.ed.invalidateProjectIndex()
	}
	c.ed.Status = "Undo " + c.label
	return nil
}

func (e *Editor) scanRegisteredDataTables() []scannedDataTable {
	if e == nil || e.tableTypes == nil {
		return nil
	}
	openRel := ""
	if e.table != nil && e.table.doc != nil {
		openRel = e.dataTableMatchPath(e.table.path)
	}
	var out []scannedDataTable
	seenOpen := false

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
			rt := e.tableTypes.Match(file)
			if rt == nil {
				return nil
			}
			isOpen := openRel != "" && file == openRel
			if isOpen {
				seenOpen = true
			}
			out = append(out, scannedDataTable{
				rel:       file,
				abs:       filepath.Join(root, filepath.FromSlash(file)),
				tableName: e.tableTypes.TableName(file),
				rowType:   rt,
				isOpen:    isOpen,
			})
			return nil
		})
	}
	if !seenOpen && e.table != nil && e.table.doc != nil && e.table.rowType != nil {
		if name := e.tableTypes.TableName(openRel); name != "" {
			out = append(out, scannedDataTable{
				rel:       openRel,
				abs:       e.table.path,
				tableName: name,
				rowType:   e.table.rowType,
				isOpen:    true,
			})
		}
	}
	return out
}

func (e *Editor) loadScannedTableDoc(tbl scannedDataTable) *datatable.Document {
	if tbl.isOpen && e.table != nil && e.table.doc != nil {
		return e.table.doc
	}
	data, err := os.ReadFile(tbl.abs)
	if err != nil {
		return nil
	}
	doc, err := datatable.ParseDocument(tbl.abs, data)
	if err != nil {
		return nil
	}
	return doc
}

func rowTypeRefsTable(rt *datatable.RowType, targetTable string) bool {
	if rt == nil || targetTable == "" {
		return false
	}
	for _, spec := range rt.RefColumns() {
		if spec.Ref == targetTable {
			return true
		}
	}
	return false
}

func rewriteDocumentRefs(doc *datatable.Document, rt *datatable.RowType, file, targetTable string, keyKind datatable.ValueKind, oldKey, newKey string) (int, error) {
	if doc == nil || !rowTypeRefsTable(rt, targetTable) {
		return 0, nil
	}
	count := 0
	for rowIdx := range doc.RowCount() {
		row := doc.Row(rowIdx)
		for _, cell := range row.Cells {
			spec, ok := rt.Column(cell.Key)
			if !ok || spec.Ref != targetTable {
				continue
			}
			if spec.Kind == datatable.KindList {
				if cell.Value.Kind != datatable.KindList {
					continue
				}
				elemKind := spec.ElemKind
				if elemKind == datatable.KindNull {
					elemKind = keyKind
				}
				var (
					newElem      datatable.Value
					parsedNewVal bool
				)
				changed := false
				updated := make([]datatable.Value, len(cell.Value.List))
				for i, item := range cell.Value.List {
					if valueMatchesKey(item, elemKind, oldKey) {
						if !parsedNewVal {
							var err error
							newElem, err = datatable.ParseValue(elemKind, newKey)
							if err != nil {
								return 0, err
							}
							parsedNewVal = true
						}
						updated[i] = newElem.Clone()
						changed = true
						count++
					} else {
						updated[i] = item.Clone()
					}
				}
				if changed {
					if err := doc.SetCell(rowIdx, cell.Key, datatable.ListValue(updated...)); err != nil {
						return 0, err
					}
				}
				continue
			}
			if !valueMatchesKey(cell.Value, spec.Kind, oldKey) {
				continue
			}
			newVal, err := rt.ParseCellText(file, rowIdx, cell.Key, newKey)
			if err != nil {
				return 0, err
			}
			if err := doc.SetCell(rowIdx, cell.Key, newVal); err != nil {
				return 0, err
			}
			count++
		}
	}
	return count, nil
}

func valueMatchesKey(v datatable.Value, kind datatable.ValueKind, key string) bool {
	if v.Kind == datatable.KindNull {
		return false
	}
	if kind == datatable.KindNumber || v.Kind == datatable.KindNumber {
		if iv, ok := v.Int64(); ok {
			if ik, err := strconv.ParseInt(key, 10, 64); err == nil {
				return iv == ik
			}
		}
		if uv, ok := v.Uint64(); ok {
			if uk, err := strconv.ParseUint(key, 10, 64); err == nil {
				return uv == uk
			}
		}
	}
	return v.Display() == key
}

func rowKeyDisplay(row datatable.Row, rt *datatable.RowType, keySpec datatable.ColumnSpec) string {
	for _, c := range row.Cells {
		if spec, ok := rt.Column(c.Key); ok && spec.Name == keySpec.Name {
			return c.Value.Display()
		}
	}
	return datatable.ZeroValue(keySpec.Kind).Display()
}

func rowActualCellKey(row datatable.Row, rt *datatable.RowType, canonical string) string {
	for _, c := range row.Cells {
		if spec, ok := rt.Column(c.Key); ok && spec.Name == canonical {
			return c.Key
		}
	}
	return canonical
}

func nextUniqueDefaultKey(doc *datatable.Document, rt *datatable.RowType, spec datatable.ColumnSpec) datatable.Value {
	used := make(map[string]bool, doc.RowCount())
	for i := range doc.RowCount() {
		used[rowKeyDisplay(doc.Row(i), rt, spec)] = true
	}
	zero := datatable.ZeroValue(spec.Kind)
	if !used[zero.Display()] && rt.ValidateCell("", doc.RowCount(), spec.Name, zero) == nil {
		return zero
	}
	// Cap search attempts so restrictive schema constraints (e.g. pattern, enum, maxLength, or
	// bounded integer ranges) fail fast through ValidateRow/ValidateDocument instead of looping forever.
	maxAttempts := doc.RowCount() + 1024
	if spec.Kind == datatable.KindNumber {
		for n := int64(1); n <= int64(maxAttempts); n++ {
			cand := datatable.IntValue(n)
			if !used[cand.Display()] && rt.ValidateCell("", doc.RowCount(), spec.Name, cand) == nil {
				return cand
			}
		}
		return zero
	}
	for n := 1; n <= maxAttempts; n++ {
		cand := datatable.StringValue(fmt.Sprintf("row_%d", n))
		if !used[cand.Display()] && rt.ValidateCell("", doc.RowCount(), spec.Name, cand) == nil {
			return cand
		}
	}
	return zero
}
