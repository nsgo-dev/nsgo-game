package editor

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// DataTablePanelView renders the Data Table editor below the viewport while a YAML data
// table is open: table path and row-type badge, filter input, Add Row / Save Table / Close
// buttons, validation error banner, sortable column headers with inferred kinds, and a
// scrollable grid of rows with move up/down, delete, and kind-aware cell editors.
func DataTablePanelView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	return core.Show{
		When: func() bool {
			_ = rev.Get()
			return ed.table != nil
		},
		Then: func(cx *core.Scope) core.Node { return dataTablePanel(cx, ed, rev) },
	}
}

func dataTablePanel(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	p := ed.Palette(cx)
	disabled := func() bool {
		_ = rev.Get()
		return ed.Playing()
	}
	saveShortcut := FormatShortcut(ed.EffectiveShortcut(CmdSave), cx.Env().OS())

	// structure changes when columns, column kinds, visible row order, filter emptiness, loading state, theme appearance, or the open table path change,
	// so editing a cell's value in place does not remount inputs and steal focus.
	structure := core.NewMemo(cx, func() string {
		_ = rev.Get()
		if ed.table == nil || ed.table.doc == nil {
			return ""
		}
		var b strings.Builder
		b.WriteString(ed.table.path)
		if cat := ed.DataTableRPGCategory(); cat != "" {
			b.WriteByte('#')
			b.WriteString(cat)
		}
		if cx.Dark() {
			b.WriteString("|D")
		} else {
			b.WriteString("|L")
		}
		b.WriteByte('|')
		b.WriteString(ed.ResolvedLanguage())
		if ed.table.loading {
			b.WriteString("|loading")
		}
		if strings.TrimSpace(ed.DataTableFilter()) != "" {
			b.WriteString("|filtered")
		}
		b.WriteByte('|')
		for _, c := range ed.DataTableColumns() {
			b.WriteString(c.Name)
			b.WriteByte(':')
			b.WriteString(c.Kind.String())
			if c.Kind == datatable.KindList && c.ElemKind != datatable.KindNull {
				b.WriteByte('<')
				b.WriteString(c.ElemKind.String())
				b.WriteByte('>')
			}
			if c.IsKey {
				b.WriteString(":key")
			}
			if c.RefTable != "" {
				b.WriteString(":ref=")
				b.WriteString(c.RefTable)
				if len(ed.DataTableRefTargets(c.RefTable)) > 0 {
					b.WriteString(":1")
				} else {
					b.WriteString(":0")
				}
			}
			if c.IsTextKey {
				b.WriteString(":textkey")
				if len(ed.DataTableTextKeys()) > 0 {
					b.WriteString(":1")
				} else {
					b.WriteString(":0")
				}
			}
			b.WriteByte(',')
		}
		b.WriteByte('|')
		for _, r := range ed.DataTableViewRows() {
			b.WriteString(strconv.Itoa(r))
			b.WriteByte(',')
		}
		return b.String()
	})

	header := specPanelHeader(p,
		specPanelTitle(p, "", lucide.Table2, ed.T("datatable.title"), nil),
		core.Text{
			TestID: "datatable-path",
			ContentFunc: func() string {
				_ = rev.Get()
				path := ed.DataTablePath()
				if path == "" {
					return ed.T("datatable.untitled")
				}
				name := filepath.Base(path)
				if cat := ed.DataTableRPGCategory(); cat != "" {
					return name + " [" + dataTableRPGCategoryLabel(ed, cat) + "]"
				}
				if rt := ed.DataTableRowType(); rt != nil {
					return name + " (" + rt.Name() + ")"
				}
				return name
			},
			Style: core.Style{
				FontFamily: core.FontMonospace,
				FontSize:   11.5,
				Color:      p.TextMuted,
			},
		},
		core.View{
			Style: core.Style{Width: core.Pt(188)},
			Children: []core.Node{ui.Input{
				TestID:      "datatable-filter",
				Label:       ed.T("datatable.filterLabel"),
				Placeholder: ed.T("datatable.filterPlaceholder"),
				Style:       specInputStyle(p),
				Value: func() string {
					_ = rev.Get()
					return ed.DataTableFilter()
				},
				OnChange: func(text string) {
					ed.SetDataTableFilter(text)
				},
			}},
		},
		core.View{Style: core.Style{FlexGrow: 1}},
		specPanelButton(p, specPanelButtonSpec{
			TestID:   "datatable-copy-tsv",
			Text:     ed.T("datatable.copyTSV"),
			Icon:     lucide.Copy,
			Label:    ed.T("datatable.copyTSV"),
			Tooltip:  ed.T("datatable.copyTSVTooltip"),
			Variant:  specBtnQuiet,
			Compact:  true,
			Disabled: disabled,
			OnPress: func() {
				_, err := ed.CopyDataTableTSV()
				ed.report(err)
			},
		}),
		specPanelButton(p, specPanelButtonSpec{
			TestID:  "datatable-paste-tsv",
			Text:    ed.T("datatable.pasteTSV"),
			Icon:    lucide.ClipboardPaste,
			Label:   ed.T("datatable.pasteTSV"),
			Tooltip: ed.T("datatable.pasteTSVTooltip"),
			Variant: specBtnQuiet,
			Compact: true,
			Disabled: func() bool {
				return disabled() || ed.DataTableRPGCategory() != ""
			},
			OnPress: func() {
				_, err := ed.PasteDataTableFromClipboard()
				ed.report(err)
			},
		}),
		specPanelButton(p, specPanelButtonSpec{
			TestID:   "datatable-add-row",
			Text:     ed.T("datatable.addRow"),
			Icon:     lucide.Plus,
			Label:    ed.T("datatable.addRow"),
			Tooltip:  ed.T("datatable.addRowTooltip"),
			Variant:  specBtnSecondary,
			Compact:  true,
			Disabled: disabled,
			OnPress: func() {
				_, _ = ed.AddDataTableRow()
			},
		}),
		specPanelButton(p, specPanelButtonSpec{
			TestID:   "datatable-save",
			Text:     ed.T("datatable.saveTable"),
			Icon:     lucide.Save,
			Label:    ed.T("datatable.saveTable"),
			Tooltip:  specShortcutTip(ed.T("datatable.saveTable"), saveShortcut),
			Variant:  specBtnQuiet,
			Compact:  true,
			Disabled: disabled,
			OnPress: func() {
				ed.report(ed.saveDataTableFromPanel())
			},
		}),
		specPanelButton(p, specPanelButtonSpec{
			TestID:   "datatable-close",
			Icon:     lucide.X,
			Label:    ed.T("datatable.closeTable"),
			Tooltip:  specShortcutTip(ed.T("datatable.closeTable"), "Esc"),
			Variant:  specBtnGhost,
			Compact:  true,
			Disabled: disabled,
			OnPress: func() {
				ed.report(ed.CloseDataTable())
			},
		}),
	)

	errorBanner := core.Show{
		When: func() bool {
			_ = rev.Get()
			return ed.DataTableError() != nil
		},
		Then: func(cx *core.Scope) core.Node {
			p := ed.Palette(cx)
			dismissBtn := specPanelButton(p, specPanelButtonSpec{
				TestID:  "datatable-error-dismiss",
				Icon:    lucide.X,
				Label:   ed.T("datatable.dismissErrorLabel"),
				Tooltip: ed.T("datatable.dismissError"),
				Variant: specBtnGhost,
				Compact: true,
				OnPress: ed.ClearDataTableError,
			})
			return core.View{
				Style: core.Style{Padding: core.Edges{Top: specSpace8, Left: specSpace16, Right: specSpace16}, FlexShrink: core.NoShrink},
				Children: []core.Node{
					specStatusBanner(p, "datatable-error", false, "", func() string {
						_ = rev.Get()
						if err := ed.DataTableError(); err != nil {
							return err.Error()
						}
						return ""
					}, dismissBtn),
				},
			}
		},
	}

	renameBanner := core.Show{
		When: func() bool {
			_ = rev.Get()
			_, ok := ed.DataTableKeyRenameOffer()
			return ok
		},
		Then: func(cx *core.Scope) core.Node {
			p := ed.Palette(cx)
			actions := core.View{
				Style: core.Style{Direction: core.Row, Gap: specSpace4, AlignItems: core.AlignCenter},
				Children: []core.Node{
					specPanelButton(p, specPanelButtonSpec{
						TestID:   "datatable-rename-refs-apply",
						Text:     ed.T("datatable.renameRefsAction"),
						Label:    ed.T("datatable.renameRefsAction"),
						Variant:  specBtnSecondary,
						Compact:  true,
						Disabled: disabled,
						OnPress: func() {
							ed.report(ed.ApplyDataTableKeyRenameRefs())
						},
					}),
					specPanelButton(p, specPanelButtonSpec{
						TestID:  "datatable-rename-refs-dismiss",
						Icon:    lucide.X,
						Label:   ed.T("datatable.dismissRenameRefs"),
						Tooltip: ed.T("datatable.dismissRenameRefs"),
						Variant: specBtnGhost,
						Compact: true,
						OnPress: ed.DismissDataTableKeyRenameOffer,
					}),
				},
			}
			return core.View{
				Style: core.Style{Padding: core.Edges{Top: specSpace8, Left: specSpace16, Right: specSpace16}, FlexShrink: core.NoShrink},
				Children: []core.Node{
					specStatusBanner(p, "datatable-rename-refs-banner", true, "", func() string {
						_ = rev.Get()
						offer, ok := ed.DataTableKeyRenameOffer()
						if !ok {
							return ""
						}
						return ed.T("datatable.renameRefsBanner",
							l10n.Param("old", offer.OldKey),
							l10n.Param("new", offer.NewKey),
							l10n.Param("count", offer.RefCount),
							l10n.Param("files", len(offer.Files)),
						)
					}, actions),
				},
			}
		},
	}

	grid := ui.ScrollView{
		Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
		ContentStyle: core.Style{
			Padding: core.Symmetric(specSpace8, specSpace16),
			Gap:     specSpace8,
		},
		Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			if structure.Get() == "" || ed.table == nil || ed.table.doc == nil {
				return nil
			}
			p := ed.Palette(cx)
			if ed.DataTableLoading() {
				return specLoadingState(p, "datatable-loading", ed.T("datatable.loading"))
			}
			cols := ed.DataTableColumns()
			viewRows := ed.DataTableViewRows()
			rows := make([]core.Node, 0, len(viewRows)+1)
			rows = append(rows, dataTableHeaderRow(cx, p, ed, rev, cols))
			if len(viewRows) == 0 {
				if strings.TrimSpace(ed.DataTableFilter()) != "" {
					clearBtn := specPanelButton(p, specPanelButtonSpec{
						TestID:     "datatable-clear-filter",
						Text:       ed.T("datatable.clearFilter"),
						Icon:       lucide.X,
						Label:      ed.T("datatable.clearFilterLabel"),
						Tooltip:    ed.T("datatable.clearFilterLabel"),
						Variant:    specBtnQuiet,
						Compact:    true,
						InsetFocus: true,
						OnPress: func() {
							ed.SetDataTableFilter("")
						},
					})
					rows = append(rows, specEmptyState(p, "datatable-empty", lucide.SearchX, p.TextFaint, ed.T("datatable.emptyFilteredTitle"), ed.T("datatable.emptyFilteredDesc"), clearBtn))
				} else {
					addBtn := specPanelButton(p, specPanelButtonSpec{
						TestID:     "datatable-empty-add",
						Text:       ed.T("datatable.addRow"),
						Icon:       lucide.Plus,
						Label:      ed.T("datatable.addFirstRow"),
						Tooltip:    ed.T("datatable.addRowTooltip"),
						Variant:    specBtnSecondary,
						Compact:    true,
						InsetFocus: true,
						Disabled:   disabled,
						OnPress: func() {
							_, _ = ed.AddDataTableRow()
						},
					})
					rows = append(rows, specEmptyState(p, "datatable-empty", lucide.Table, p.TextFaint, ed.T("datatable.emptyTitle"), ed.T("datatable.emptyDesc"), addBtn))
				}
			} else {
				for _, docRow := range viewRows {
					rows = append(rows, dataTableDataRow(cx, p, ed, rev, docRow, cols, disabled))
				}
			}
			return core.View{TestID: "datatable-grid", Style: core.Style{Gap: specSpace4}, Children: rows}
		})},
	}

	rpgCategoryBar := core.Show{
		When: func() bool {
			_ = rev.Get()
			return len(ed.DataTableRPGCategories()) > 1
		},
		Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				_ = rev.Get()
				p := ed.Palette(cx)
				cats := ed.DataTableRPGCategories()
				active := ed.DataTableRPGCategory()
				tabs := make([]core.Node, 0, len(cats))
				for _, cat := range cats {
					cat := cat
					variant := specBtnQuiet
					if cat == active {
						variant = specBtnSecondary
					}
					catLabel := dataTableRPGCategoryLabel(ed, cat)
					tabs = append(tabs, specPanelButton(p, specPanelButtonSpec{
						TestID:   "datatable-rpg-cat-" + cat,
						Text:     catLabel,
						Label:    catLabel,
						Variant:  variant,
						Compact:  true,
						Disabled: disabled,
						OnPress: func() {
							ed.report(ed.SetDataTableRPGCategory(cat))
						},
					}))
				}
				return core.View{
					TestID: "datatable-rpg-categories",
					Style: core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        specSpace4,
						Padding:    core.Edges{Top: specSpace4, Left: specSpace16, Right: specSpace16},
						FlexShrink: core.NoShrink,
					},
					Children: tabs,
				}
			})
		},
	}

	pastePreviewBanner := core.Show{
		When: func() bool {
			_ = rev.Get()
			_, ok := ed.DataTablePastePreview()
			return ok
		},
		Then: func(cx *core.Scope) core.Node {
			p := ed.Palette(cx)
			headerRow := core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        specSpace8,
				},
				Children: []core.Node{
					core.Text{
						TestID: "datatable-paste-summary",
						ContentFunc: func() string {
							_ = rev.Get()
							preview, ok := ed.DataTablePastePreview()
							if !ok {
								return ""
							}
							if preview.AddedRows > 0 {
								return ed.T("datatable.pastePreviewAdded",
									l10n.Param("rows", preview.RowCount),
									l10n.Param("cols", preview.ColCount),
									l10n.Param("row", preview.AnchorRow+1),
									l10n.Param("col", preview.AnchorCol),
									l10n.Param("added", preview.AddedRows),
								)
							}
							return ed.T("datatable.pastePreviewSummary",
								l10n.Param("rows", preview.RowCount),
								l10n.Param("cols", preview.ColCount),
								l10n.Param("row", preview.AnchorRow+1),
								l10n.Param("col", preview.AnchorCol),
							)
						},
						Style: core.Style{
							FontSize:   12,
							FontWeight: core.FontWeightMedium,
							Color:      p.TextPrimary,
						},
					},
					core.View{Style: core.Style{FlexGrow: 1}},
					specPanelButton(p, specPanelButtonSpec{
						TestID:  "datatable-paste-apply",
						Text:    ed.T("datatable.pasteApply"),
						Label:   ed.T("datatable.pasteApply"),
						Variant: specBtnPrimary,
						Compact: true,
						Disabled: func() bool {
							_ = rev.Get()
							cur, ok := ed.DataTablePastePreview()
							return disabled() || !ok || !cur.Valid()
						},
						OnPress: func() {
							ed.report(ed.ApplyDataTablePaste())
						},
					}),
					specPanelButton(p, specPanelButtonSpec{
						TestID:  "datatable-paste-cancel",
						Text:    ed.T("datatable.pasteCancel"),
						Label:   ed.T("datatable.pasteCancel"),
						Variant: specBtnGhost,
						Compact: true,
						OnPress: ed.CancelDataTablePaste,
					}),
				},
			}

			invalidNotice := core.Show{
				When: func() bool {
					_ = rev.Get()
					cur, ok := ed.DataTablePastePreview()
					return ok && !cur.Valid()
				},
				Then: func(cx *core.Scope) core.Node {
					p := ed.Palette(cx)
					return core.Text{
						TestID: "datatable-paste-invalid",
						ContentFunc: func() string {
							_ = rev.Get()
							cur, ok := ed.DataTablePastePreview()
							if !ok {
								return ""
							}
							return ed.T("datatable.pastePreviewInvalid",
								l10n.Param("count", cur.InvalidCount()),
							)
						},
						Style: core.Style{
							FontSize: 11.5,
							Color:    p.Problem().Fg,
						},
					}
				},
			}

			details := core.Dynamic(func(cx *core.Scope) core.Node {
				_ = rev.Get()
				p := ed.Palette(cx)
				preview, ok := ed.DataTablePastePreview()
				if !ok {
					return nil
				}
				const maxPreviewLines = 8
				var lines []core.Node
				shown := 0
				for i, cell := range preview.Cells {
					if shown >= maxPreviewLines {
						break
					}
					if !preview.Valid() && cell.Err == nil {
						continue
					}
					shown++
					rowTag := ed.T("datatable.pastePreviewRow", l10n.Param("row", cell.DocRow+1))
					if cell.AddedRow {
						rowTag += " (" + ed.T("datatable.pastePreviewNewRow") + ")"
					}
					colName := cell.Col
					if colName == "" {
						var ce *datatable.CellError
						if errors.As(cell.Err, &ce) && ce.Field != "" {
							colName = ce.Field
						} else {
							colName = ed.T("datatable.pastePreviewCol", l10n.Param("col", preview.AnchorColIndex+1))
						}
					}
					line := fmt.Sprintf("%s · %s = %q", rowTag, colName, cell.Raw)
					color := p.TextSecondary
					if cell.Err != nil {
						line = fmt.Sprintf("%s · %s: %v", rowTag, colName, cell.Err)
						color = p.Problem().Fg
					}
					lines = append(lines, core.Text{
						TestID:  fmt.Sprintf("datatable-paste-cell-%d", i),
						Content: line,
						Style: core.Style{
							FontFamily: core.FontMonospace,
							FontSize:   11,
							Color:      color,
						},
					})
				}
				for i, rerr := range preview.RowErrors {
					if shown >= maxPreviewLines {
						break
					}
					shown++
					lines = append(lines, core.Text{
						TestID:  fmt.Sprintf("datatable-paste-row-err-%d", i),
						Content: rerr.Error(),
						Style: core.Style{
							FontFamily: core.FontMonospace,
							FontSize:   11,
							Color:      p.Problem().Fg,
						},
					})
				}
				if len(lines) == 0 {
					return nil
				}
				return core.View{
					Style:    core.Style{Gap: specSpace4},
					Children: lines,
				}
			})

			return core.View{
				TestID: "datatable-paste-preview",
				Style: core.Style{
					Padding:    core.Edges{Top: specSpace8, Left: specSpace16, Right: specSpace16},
					FlexShrink: core.NoShrink,
				},
				Children: []core.Node{
					core.View{
						StyleFunc: func() core.Style {
							_ = rev.Get()
							borderColor := p.Accent.Edge
							if cur, ok := ed.DataTablePastePreview(); ok && !cur.Valid() {
								borderColor = p.Problem().Edge
							}
							return core.Style{
								Background:   p.Raised,
								BorderWidth:  1,
								BorderColor:  borderColor,
								CornerRadius: specRadiusCard,
								Padding:      core.Symmetric(specSpace8, specSpace12),
								Gap:          specSpace4,
							}
						},
						Children: []core.Node{headerRow, invalidNotice, details},
					},
				},
			}
		},
	}

	return specPanelContainer(cx, p, "datatable-panel", ed.T("datatable.title"), 256, header, rpgCategoryBar, errorBanner, renameBanner, pastePreviewBanner, grid)
}

func dataTableRPGCategoryLabel(ed *Editor, cat string) string {
	switch cat {
	case "classes", "actors", "skills", "enemies", "troops":
		return ed.T("datatable.rpgCat." + cat)
	default:
		return cat
	}
}

func dataTableSortOrderLabel(ed *Editor, order SortOrder) string {
	switch order {
	case SortAsc:
		return ed.T("datatable.sortAsc")
	case SortDesc:
		return ed.T("datatable.sortDesc")
	default:
		return order.String()
	}
}

func isStructuredDataTableColumn(col DataTableColumn) bool {
	return col.Kind == datatable.KindMap ||
		(col.Kind == datatable.KindList && (col.ElemKind == datatable.KindMap || col.ElemKind == datatable.KindList))
}

func dataTableColWidth(col DataTableColumn) core.Points {
	if col.IsTextKey {
		return 300
	}
	if isStructuredDataTableColumn(col) {
		return 248
	}
	if col.RefTable != "" {
		return 208
	}
	return 144
}

func dataTableHeaderRow(cx *core.Scope, p theme.Palette, ed *Editor, rev *core.Signal[uint64], cols []DataTableColumn) core.Node {
	cells := make([]core.Node, 0, len(cols)+1)
	cells = append(cells, core.View{
		Style: core.Style{Width: core.Pt(120), JustifyContent: core.JustifyCenter},
		Children: []core.Node{
			specSectionLabel(p, ed.T("datatable.colRow")),
		},
	})
	for _, col := range cols {
		c := col
		kindTag := ""
		switch {
		case c.IsKey:
			kindTag = " [key]"
		case c.RefTable != "":
			kindTag = " [→ " + c.RefTable + "]"
		case c.IsTextKey:
			kindTag = " [textkey]"
		case c.Kind != datatable.KindNull:
			kindTag = " [" + c.Kind.String() + "]"
		}
		// Memoize this column's sort order so unrelated rev ticks do not remount its icon.
		colOrder := core.NewMemo(cx, func() SortOrder {
			_ = rev.Get()
			sortCol, order := ed.DataTableSort()
			if sortCol == c.Name {
				return order
			}
			return SortNone
		})
		cells = append(cells, core.View{
			Style: core.Style{Width: core.Pt(dataTableColWidth(c))},
			Children: []core.Node{
				specPanelButton(p, specPanelButtonSpec{
					TestID: "datatable-col-" + c.Name,
					Text:   c.Name + kindTag,
					IconFunc: func() *core.SVG {
						switch colOrder.Get() {
						case SortAsc:
							return lucide.ArrowUp()
						case SortDesc:
							return lucide.ArrowDown()
						default:
							return lucide.ArrowUpDown()
						}
					},
					LabelFunc: func() string {
						if order := colOrder.Get(); order != SortNone {
							return ed.T("datatable.sortByOrder", l10n.Param("col", c.Name), l10n.Param("order", dataTableSortOrderLabel(ed, order)))
						}
						return ed.T("datatable.sortBy", l10n.Param("col", c.Name))
					},
					Tooltip:    ed.T("datatable.sortBy", l10n.Param("col", c.Name)),
					Variant:    specBtnGhost,
					Compact:    true,
					InsetFocus: true,
					Style: core.Style{
						Width:          core.Pct(100),
						JustifyContent: core.JustifyStart,
						Padding:        core.Symmetric(0, specSpace8),
					},
					OnPress: func() {
						sortCol, order := ed.DataTableSort()
						if sortCol != c.Name {
							ed.SetDataTableSort(c.Name, SortAsc)
							return
						}
						switch order {
						case SortAsc:
							ed.SetDataTableSort(c.Name, SortDesc)
						case SortDesc:
							ed.SetDataTableSort("", SortNone)
						default:
							ed.SetDataTableSort(c.Name, SortAsc)
						}
					},
				}),
			},
		})
	}
	return core.View{
		TestID: "datatable-header",
		Style: core.Style{
			Direction:   core.Row,
			AlignItems:  core.AlignCenter,
			Gap:         specSpace8,
			Padding:     core.Edges{Bottom: specSpace4},
			Borders:     core.Edges{Bottom: 1},
			BorderColor: p.Line,
		},
		Children: cells,
	}
}

func dataTableDataRow(cx *core.Scope, p theme.Palette, ed *Editor, rev *core.Signal[uint64], docRow int, cols []DataTableColumn, disabled func() bool) core.Node {
	canReorder := func() bool {
		_ = rev.Get()
		if ed.Playing() || ed.table == nil || ed.table.doc == nil {
			return false
		}
		_, order := ed.DataTableSort()
		return order == SortNone && strings.TrimSpace(ed.DataTableFilter()) == ""
	}

	controls := core.View{
		Style: core.Style{
			Direction:  core.Row,
			Gap:        specSpace4,
			Width:      core.Pt(120),
			AlignItems: core.AlignCenter,
		},
		Children: []core.Node{
			core.Text{
				TestID:  fmt.Sprintf("datatable-row-%d-index", docRow),
				Content: strconv.Itoa(docRow + 1),
				Style: core.Style{
					Width:       core.Pt(24),
					FontFamily:  core.FontMonospace,
					FontSize:    11.5,
					FontVariant: core.FontTabularNums,
					Color:       p.TextFaint,
				},
			},
			specPanelButton(p, specPanelButtonSpec{
				TestID:     fmt.Sprintf("datatable-row-%d-up", docRow),
				Icon:       lucide.ChevronUp,
				Label:      ed.T("datatable.moveRowUp", l10n.Param("row", docRow+1)),
				Tooltip:    ed.T("datatable.moveRowUp", l10n.Param("row", docRow+1)),
				Variant:    specBtnGhost,
				Compact:    true,
				InsetFocus: true,
				Disabled: func() bool {
					return !canReorder() || docRow <= 0
				},
				OnPress: func() {
					_ = ed.MoveDataTableRow(docRow, docRow-1)
				},
			}),
			specPanelButton(p, specPanelButtonSpec{
				TestID:     fmt.Sprintf("datatable-row-%d-down", docRow),
				Icon:       lucide.ChevronDown,
				Label:      ed.T("datatable.moveRowDown", l10n.Param("row", docRow+1)),
				Tooltip:    ed.T("datatable.moveRowDown", l10n.Param("row", docRow+1)),
				Variant:    specBtnGhost,
				Compact:    true,
				InsetFocus: true,
				Disabled: func() bool {
					if !canReorder() || ed.table == nil || ed.table.doc == nil {
						return true
					}
					return docRow >= ed.table.doc.RowCount()-1
				},
				OnPress: func() {
					_ = ed.MoveDataTableRow(docRow, docRow+1)
				},
			}),
			specPanelButton(p, specPanelButtonSpec{
				TestID:     countedID(fmt.Sprintf("datatable-row-%d-delete", docRow), ed.table.doc.RowCount()),
				Icon:       lucide.Trash,
				Label:      ed.T("datatable.deleteRow", l10n.Param("row", docRow+1)),
				Tooltip:    ed.T("datatable.deleteRow", l10n.Param("row", docRow+1)),
				Variant:    specBtnGhost,
				Compact:    true,
				InsetFocus: true,
				Disabled:   disabled,
				OnPress: func() {
					_ = ed.DeleteDataTableRow(docRow)
				},
			}),
		},
	}

	cells := make([]core.Node, 0, len(cols)+1)
	cells = append(cells, controls)
	for _, col := range cols {
		cells = append(cells, core.View{
			Style:    core.Style{Width: core.Pt(dataTableColWidth(col))},
			Children: []core.Node{dataTableCellControl(cx, p, ed, rev, docRow, col, disabled)},
		})
	}
	return core.View{
		TestID: fmt.Sprintf("datatable-row-%d", docRow),
		StyleFunc: func() core.Style {
			_ = rev.Get()
			s := core.Style{
				Direction:    core.Row,
				MinHeight:    core.Pt(specRowHeight),
				Gap:          specSpace8,
				AlignItems:   core.AlignCenter,
				CornerRadius: specRadiusButton,
			}
			if ed.DataTableSelectedRow() == docRow {
				s.Background = p.Accent.Fill
				s.BorderWidth = 1
				s.BorderColor = p.Accent.Edge
			}
			return s
		},
		Children: cells,
	}
}

func currentCellText(ed *Editor, docRow int, col string) string {
	if ed == nil || ed.table == nil || ed.table.doc == nil {
		return ""
	}
	v, ok := ed.table.doc.Cell(docRow, col)
	if !ok {
		return ""
	}
	return v.Display()
}

func firstListRefKey(ed *Editor, docRow int, col, refTable string) string {
	if ed == nil || ed.table == nil || ed.table.doc == nil {
		return ""
	}
	v, ok := ed.table.doc.Cell(docRow, col)
	if !ok || v.Kind != datatable.KindList || len(v.List) == 0 {
		return ""
	}
	targets := ed.DataTableRefTargets(refTable)
	valid := make(map[string]bool, len(targets))
	for _, t := range targets {
		valid[t.Key] = true
	}
	for _, item := range v.List {
		k := item.Display()
		if valid[k] {
			return k
		}
	}
	return ""
}

func dataTableRefTargetExists(targets []DataTableRefTarget, key string) bool {
	if key == "" {
		return false
	}
	for _, t := range targets {
		if t.Key == key {
			return true
		}
	}
	return false
}

func dataTableCellControl(cx *core.Scope, p theme.Palette, ed *Editor, rev *core.Signal[uint64], docRow int, col DataTableColumn, disabled func() bool) core.Node {
	testID := fmt.Sprintf("datatable-cell-%d-%s", docRow, col.Name)
	label := ed.T("datatable.cellLabel", l10n.Param("row", docRow+1), l10n.Param("col", col.Name))

	if col.RefTable != "" && col.Kind != datatable.KindList && len(ed.DataTableRefTargets(col.RefTable)) > 0 {
		refTable := col.RefTable
		optionsFunc := func() []ui.Option[string] {
			_ = rev.Get()
			targets := ed.DataTableRefTargets(refTable)
			cur := currentCellText(ed, docRow, col.Name)
			opts := make([]ui.Option[string], 0, len(targets)+1)
			if cur != "" && !dataTableRefTargetExists(targets, cur) {
				opts = append(opts, ui.Option[string]{
					Value: cur,
					Label: ed.T("datatable.missingRefOption", l10n.Param("key", cur)),
				})
			}
			for _, t := range targets {
				opts = append(opts, ui.Option[string]{Value: t.Key, Label: t.Key})
			}
			return opts
		}
		picker := ui.Select[string]{
			TestID:      testID,
			Label:       label,
			Placeholder: ed.T("datatable.pickRefPlaceholder", l10n.Param("table", refTable)),
			OptionsFunc: optionsFunc,
			Disabled:    disabled,
			Invalid: func() bool {
				_ = rev.Get()
				cur := currentCellText(ed, docRow, col.Name)
				if cur == "" {
					return false
				}
				return !dataTableRefTargetExists(ed.DataTableRefTargets(refTable), cur)
			},
			Value: func() string {
				_ = rev.Get()
				return currentCellText(ed, docRow, col.Name)
			},
			OnChange: func(v string) {
				ed.SetDataTableSelectedCell(docRow, col.Name)
				_ = ed.SetDataTableCellText(docRow, col.Name, v)
			},
		}
		jumpBtn := specPanelButton(p, specPanelButtonSpec{
			TestID: testID + "-jump",
			Icon:   lucide.ArrowUpRight,
			LabelFunc: func() string {
				_ = rev.Get()
				return ed.T("datatable.jumpToRef", l10n.Param("table", refTable), l10n.Param("key", currentCellText(ed, docRow, col.Name)))
			},
			Tooltip:    ed.T("datatable.jumpToRef", l10n.Param("table", refTable), l10n.Param("key", currentCellText(ed, docRow, col.Name))),
			Variant:    specBtnGhost,
			Compact:    true,
			InsetFocus: true,
			Disabled: func() bool {
				_ = rev.Get()
				if disabled() {
					return true
				}
				cur := currentCellText(ed, docRow, col.Name)
				return !dataTableRefTargetExists(ed.DataTableRefTargets(refTable), cur)
			},
			OnPress: func() {
				ed.report(ed.JumpToDataTableRef(refTable, currentCellText(ed, docRow, col.Name)))
			},
		})
		return core.View{
			Style: core.Style{
				Direction:  core.Row,
				Gap:        specSpace4,
				AlignItems: core.AlignCenter,
				Width:      core.Pct(100),
			},
			Children: []core.Node{
				core.View{
					Style:    core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
					Children: []core.Node{picker},
				},
				jumpBtn,
			},
		}
	}

	if col.Kind == datatable.KindBool {
		return ui.Checkbox{
			TestID:   testID,
			Label:    label,
			Disabled: disabled,
			Style: core.Style{
				MinHeight:    core.Pt(specRowHeight),
				Color:        p.TextSecondary,
				FocusVisible: p.FocusRing(-2),
			},
			TextFunc: func() string {
				_ = rev.Get()
				if ed.table != nil && ed.table.doc != nil {
					if v, ok := ed.table.doc.Cell(docRow, col.Name); ok {
						if b, ok := v.Bool(); ok {
							return strconv.FormatBool(b)
						}
					}
				}
				return strconv.FormatBool(false)
			},
			Checked: func() bool {
				_ = rev.Get()
				if ed.table != nil && ed.table.doc != nil {
					if v, ok := ed.table.doc.Cell(docRow, col.Name); ok {
						b, _ := v.Bool()
						return b
					}
				}
				return false
			},
			OnChange: func(on bool) {
				ed.SetDataTableSelectedCell(docRow, col.Name)
				_ = ed.SetDataTableCell(docRow, col.Name, datatable.BoolValue(on))
			},
		}
	}

	if isStructuredDataTableColumn(col) {
		return dataTableStructuredCellControl(cx, p, ed, rev, docRow, col, testID, label, disabled)
	}

	draft := core.NewSignal(cx, currentCellText(ed, docRow, col.Name))
	editing := core.NewSignal(cx, false)
	invalid := core.NewSignal(cx, false)

	commit := func(text string) {
		editing.Set(false)
		if err := ed.SetDataTableCellText(docRow, col.Name, text); err != nil {
			invalid.Set(true)
			draft.Set(currentCellText(ed, docRow, col.Name))
			return
		}
		invalid.Set(false)
		draft.Set(currentCellText(ed, docRow, col.Name))
	}

	input := ui.Input{
		TestID:   testID,
		Label:    label,
		Disabled: disabled,
		Invalid:  invalid.Get,
		StyleFunc: func() core.Style {
			s := specInputStyle(p)
			if invalid.Get() {
				s.BorderColor = p.Problem().Fg
			}
			return s
		},
		Value: func() string {
			_ = rev.Get()
			if editing.Get() {
				return draft.Get()
			}
			return currentCellText(ed, docRow, col.Name)
		},
		OnFocus: func() {
			ed.SetDataTableSelectedCell(docRow, col.Name)
			draft.Set(currentCellText(ed, docRow, col.Name))
			editing.Set(true)
			invalid.Set(false)
		},
		OnChange: func(text string) {
			draft.Set(text)
			editing.Set(true)
		},
		OnSubmit: commit,
		OnBlur: func() {
			if editing.Get() {
				commit(draft.Get())
			}
		},
	}

	if col.RefTable != "" && col.Kind == datatable.KindList && len(ed.DataTableRefTargets(col.RefTable)) > 0 {
		refTable := col.RefTable
		addPicker := ui.Select[string]{
			TestID: testID + "-add",
			Label:  ed.T("datatable.addRefLabel", l10n.Param("col", col.Name)),
			OptionsFunc: func() []ui.Option[string] {
				_ = rev.Get()
				targets := ed.DataTableRefTargets(refTable)
				opts := make([]ui.Option[string], 0, len(targets)+1)
				opts = append(opts, ui.Option[string]{Value: "", Label: ed.T("datatable.addRefPlaceholder")})
				for _, t := range targets {
					opts = append(opts, ui.Option[string]{Value: t.Key, Label: t.Key})
				}
				return opts
			},
			Disabled: disabled,
			Value: func() string {
				return ""
			},
			OnChange: func(v string) {
				if v != "" {
					_ = ed.AppendDataTableListRef(docRow, col.Name, v)
				}
			},
		}
		jumpBtn := specPanelButton(p, specPanelButtonSpec{
			TestID: testID + "-jump",
			Icon:   lucide.ArrowUpRight,
			LabelFunc: func() string {
				_ = rev.Get()
				return ed.T("datatable.jumpToRef", l10n.Param("table", refTable), l10n.Param("key", firstListRefKey(ed, docRow, col.Name, refTable)))
			},
			Tooltip:    ed.T("datatable.jumpToRef", l10n.Param("table", refTable), l10n.Param("key", firstListRefKey(ed, docRow, col.Name, refTable))),
			Variant:    specBtnGhost,
			Compact:    true,
			InsetFocus: true,
			Disabled: func() bool {
				_ = rev.Get()
				return disabled() || firstListRefKey(ed, docRow, col.Name, refTable) == ""
			},
			OnPress: func() {
				if key := firstListRefKey(ed, docRow, col.Name, refTable); key != "" {
					ed.report(ed.JumpToDataTableRef(refTable, key))
				}
			},
		})
		return core.View{
			Style: core.Style{
				Direction:  core.Row,
				Gap:        specSpace4,
				AlignItems: core.AlignCenter,
				Width:      core.Pct(100),
			},
			Children: []core.Node{
				core.View{
					Style:    core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
					Children: []core.Node{input},
				},
				core.View{
					Style:    core.Style{Width: core.Pt(64)},
					Children: []core.Node{addPicker},
				},
				jumpBtn,
			},
		}
	}

	if col.IsTextKey {
		return dataTableTextKeyCellControl(p, ed, rev, docRow, col, testID, input, draft, editing, commit, disabled)
	}

	return input
}

func dataTableTextKeyCellControl(p theme.Palette, ed *Editor, rev *core.Signal[uint64], docRow int, col DataTableColumn, testID string, input ui.Input, draft *core.Signal[string], editing *core.Signal[bool], commit func(string), disabled func() bool) core.Node {
	resolvePreview := func() (text string, missing bool) {
		if col.Kind == datatable.KindList {
			var keys []string
			if editing.Get() {
				for part := range strings.SplitSeq(draft.Get(), ",") {
					if k := strings.TrimSpace(part); k != "" {
						keys = append(keys, k)
					}
				}
			} else if ed.table != nil && ed.table.doc != nil {
				if v, ok := ed.table.doc.Cell(docRow, col.Name); ok && v.Kind == datatable.KindList {
					for _, item := range v.List {
						if k := item.Display(); k != "" {
							keys = append(keys, k)
						}
					}
				}
			}
			if len(keys) == 0 {
				return "", false
			}
			parts := make([]string, 0, len(keys))
			for _, k := range keys {
				if resolved, ok := ed.ResolveDataTableTextKey(k); ok {
					parts = append(parts, resolved)
				} else {
					parts = append(parts, ed.T("datatable.missingTextKey"))
					missing = true
				}
			}
			return strings.Join(parts, ", "), missing
		}
		cur := currentCellText(ed, docRow, col.Name)
		if editing.Get() {
			cur = draft.Get()
		}
		if cur == "" {
			return "", false
		}
		if resolved, ok := ed.ResolveDataTableTextKey(cur); ok {
			return resolved, false
		}
		return ed.T("datatable.missingTextKey"), true
	}

	preview := core.Text{
		TestID: testID + "-preview",
		ContentFunc: func() string {
			_ = rev.Get()
			txt, _ := resolvePreview()
			return txt
		},
		StyleFunc: func() core.Style {
			_ = rev.Get()
			_, missing := resolvePreview()
			color := p.TextSecondary
			if missing {
				color = p.Problem().Fg
			}
			return core.Style{
				FontSize: 11.5,
				Color:    color,
			}
		},
	}

	children := []core.Node{
		core.View{
			Style:    core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(96)},
			Children: []core.Node{input},
		},
	}

	if len(ed.DataTableTextKeys()) > 0 {
		pickerLabel := ed.T("datatable.pickTextKeyLabel", l10n.Param("col", col.Name))
		if col.Kind == datatable.KindList {
			pickerLabel = ed.T("datatable.addTextKeyLabel", l10n.Param("col", col.Name))
		}
		picker := ui.Select[string]{
			TestID: testID + "-complete",
			Label:  pickerLabel,
			OptionsFunc: func() []ui.Option[string] {
				_ = rev.Get()
				keys := ed.DataTableTextKeys()
				opts := make([]ui.Option[string], 0, len(keys)+1)
				opts = append(opts, ui.Option[string]{Value: "", Label: ed.T("datatable.pickTextKeyPlaceholder")})
				for _, opt := range keys {
					lbl := opt.Key
					if opt.Found && opt.Resolved != "" {
						lbl = opt.Key + " — " + opt.Resolved
					}
					opts = append(opts, ui.Option[string]{Value: opt.Key, Label: lbl})
				}
				return opts
			},
			Disabled: disabled,
			Value:    func() string { return "" },
			OnChange: func(v string) {
				if v == "" {
					return
				}
				if col.Kind == datatable.KindList {
					_ = ed.AppendDataTableListTextKey(docRow, col.Name, v)
					return
				}
				commit(v)
			},
		}
		children = append(children, core.View{
			Style:    core.Style{Width: core.Pt(68)},
			Children: []core.Node{picker},
		})
	}

	children = append(children, core.View{
		Style: core.Style{
			FlexGrow:       1,
			FlexBasis:      core.Pt(0),
			MinWidth:       core.Pt(64),
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{preview},
	})

	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			Gap:        specSpace4,
			AlignItems: core.AlignCenter,
			Width:      core.Pct(100),
		},
		Children: children,
	}
}

func dataTableStructuredSummary(ed *Editor, v datatable.Value) string {
	switch v.Kind {
	case datatable.KindNull:
		return ed.T("datatable.nestedNull")
	case datatable.KindMap:
		if len(v.Map) == 0 {
			return "{}"
		}
		if display := v.Display(); utf8.RuneCountInString(display) <= 28 {
			return display
		}
		limit := min(len(v.Map), 2)
		keys := make([]string, limit)
		for i := range limit {
			keys[i] = v.Map[i].Key
		}
		preview := strings.Join(keys, ", ")
		if len(v.Map) > limit {
			preview += ", …"
		}
		return ed.T("datatable.nestedMapSummary", l10n.Param("count", len(v.Map)), l10n.Param("preview", preview))
	case datatable.KindList:
		if len(v.List) == 0 {
			return "[]"
		}
		return ed.T("datatable.nestedListSummary", l10n.Param("count", len(v.List)))
	default:
		return v.Display()
	}
}

func dataTableStructuredCellControl(cx *core.Scope, p theme.Palette, ed *Editor, rev *core.Signal[uint64], docRow int, col DataTableColumn, testID, label string, disabled func() bool) core.Node {
	expanded := core.NewSignal(cx, false)
	draft := core.NewSignal(cx, currentCellText(ed, docRow, col.Name))
	invalid := core.NewSignal(cx, false)

	commit := func(text string) {
		if err := ed.SetDataTableCellText(docRow, col.Name, text); err != nil {
			invalid.Set(true)
			return
		}
		invalid.Set(false)
		draft.Set(currentCellText(ed, docRow, col.Name))
		expanded.Set(false)
	}

	iconFn := lucide.Braces
	if col.Kind == datatable.KindList {
		iconFn = lucide.List
	}

	return core.Show{
		When: expanded.Get,
		Else: func(cx *core.Scope) core.Node {
			return specPanelButton(p, specPanelButtonSpec{
				TestID: testID + "-summary",
				Icon:   iconFn,
				TextFunc: func() string {
					_ = rev.Get()
					if ed.table == nil || ed.table.doc == nil {
						return ""
					}
					v, ok := ed.table.doc.Cell(docRow, col.Name)
					if !ok {
						return dataTableStructuredSummary(ed, datatable.ZeroValue(col.Kind))
					}
					return dataTableStructuredSummary(ed, v)
				},
				LabelFunc: func() string {
					return ed.T("datatable.editNestedCell", l10n.Param("row", docRow+1), l10n.Param("col", col.Name))
				},
				Tooltip:    ed.T("datatable.editNestedCell", l10n.Param("row", docRow+1), l10n.Param("col", col.Name)),
				Variant:    specBtnQuiet,
				Compact:    true,
				InsetFocus: true,
				Disabled:   disabled,
				Style: core.Style{
					Width:          core.Pct(100),
					JustifyContent: core.JustifyStart,
					FontFamily:     core.FontMonospace,
					Padding:        core.Symmetric(0, specSpace8),
				},
				OnPress: func() {
					draft.Set(currentCellText(ed, docRow, col.Name))
					invalid.Set(false)
					expanded.Set(true)
				},
			})
		},
		Then: func(cx *core.Scope) core.Node {
			input := ui.Input{
				TestID:      testID,
				Label:       label,
				Placeholder: ed.T("datatable.nestedYAMLPlaceholder"),
				Disabled:    disabled,
				Invalid:     invalid.Get,
				StyleFunc: func() core.Style {
					s := specInputStyle(p)
					s.FontFamily = core.FontMonospace
					if invalid.Get() {
						s.BorderColor = p.Problem().Fg
					}
					return s
				},
				Value:    draft.Get,
				OnChange: draft.Set,
				OnSubmit: commit,
			}
			applyBtn := specPanelButton(p, specPanelButtonSpec{
				TestID:     testID + "-apply",
				Icon:       lucide.Check,
				Label:      ed.T("datatable.applyNestedCell"),
				Tooltip:    ed.T("datatable.applyNestedCell"),
				Variant:    specBtnQuiet,
				Compact:    true,
				InsetFocus: true,
				Disabled:   disabled,
				OnPress: func() {
					commit(draft.Get())
				},
			})
			cancelBtn := specPanelButton(p, specPanelButtonSpec{
				TestID:     testID + "-cancel",
				Icon:       lucide.X,
				Label:      ed.T("datatable.cancelNestedCell"),
				Tooltip:    ed.T("datatable.cancelNestedCell"),
				Variant:    specBtnGhost,
				Compact:    true,
				InsetFocus: true,
				Disabled:   disabled,
				OnPress: func() {
					draft.Set(currentCellText(ed, docRow, col.Name))
					invalid.Set(false)
					expanded.Set(false)
				},
			})
			return core.View{
				Style: core.Style{
					Direction:  core.Row,
					Gap:        specSpace4,
					AlignItems: core.AlignCenter,
					Width:      core.Pct(100),
				},
				Children: []core.Node{
					core.View{
						Style:    core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(96)},
						Children: []core.Node{input},
					},
					applyBtn,
					cancelBtn,
				},
			}
		},
	}
}
