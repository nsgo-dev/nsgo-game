package profiler

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

func sanitizeMemoryAssetsResult(r *mcp.PerfMemoryAssetsResult) {
	if r == nil {
		return
	}
	if r.TotalBytes < 0 {
		r.TotalBytes = 0
	}
	if r.VRAMBytes < 0 {
		r.VRAMBytes = 0
	}
	if r.RAMBytes < 0 {
		r.RAMBytes = 0
	}
	for i := range r.Assets {
		if r.Assets[i].Bytes < 0 {
			r.Assets[i].Bytes = 0
		}
		r.Assets[i].Share = sanitizeNonNegFloat64(r.Assets[i].Share)
	}
}

func filterAndSortMemoryAssets(src mcp.PerfMemoryAssetsResult, kindFilter, search string, col MemorySortColumn, desc bool) mcp.PerfMemoryAssetsResult {
	out := src
	kf := strings.ToLower(strings.TrimSpace(kindFilter))
	q := strings.ToLower(strings.TrimSpace(search))

	filtered := make([]mcp.PerfMemoryAsset, 0, len(src.Assets))
	var matchedBytes int64
	for _, a := range src.Assets {
		if kf != "" && strings.ToLower(a.Kind) != kf {
			continue
		}
		if q != "" &&
			!strings.Contains(strings.ToLower(a.Name), q) &&
			!strings.Contains(strings.ToLower(a.Group), q) &&
			!strings.Contains(strings.ToLower(a.Kind), q) &&
			!strings.Contains(strings.ToLower(a.Domain), q) {
			continue
		}
		matchedBytes += a.Bytes
		filtered = append(filtered, a)
	}

	slices.SortFunc(filtered, func(a, b mcp.PerfMemoryAsset) int {
		var c int
		switch col {
		case MemorySortName:
			c = strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
			if c == 0 {
				c = strings.Compare(a.Name, b.Name)
			}
		case MemorySortGroup:
			c = strings.Compare(strings.ToLower(a.Group), strings.ToLower(b.Group))
			if c == 0 {
				c = strings.Compare(a.Group, b.Group)
			}
		case MemorySortKind:
			c = strings.Compare(a.Kind, b.Kind)
		default: // MemorySortBytes
			c = cmp.Compare(a.Bytes, b.Bytes)
		}
		if desc {
			c = -c
		}
		if c != 0 {
			return c
		}
		if c = cmp.Compare(b.Bytes, a.Bytes); c != 0 {
			return c
		}
		if c = strings.Compare(a.Group, b.Group); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})

	out.MatchedAssets = len(filtered)
	out.MatchedBytes = matchedBytes
	out.Assets = filtered
	return out
}

// SetMemorySort explicitly sets the active sort column and direction for the per-asset memory table.
func (s *State) SetMemorySort(col MemorySortColumn, desc bool) {
	if s == nil {
		return
	}
	if col < MemorySortBytes || col > MemorySortKind {
		col = MemorySortBytes
	}
	s.mu.Lock()
	changed := s.memorySortCol != col || s.memorySortDesc != desc
	if changed {
		s.memorySortCol = col
		s.memorySortDesc = desc
		s.seq++
	}
	s.mu.Unlock()
	if changed {
		s.host.Notify()
	}
}

// ToggleMemorySort selects col for the per-asset memory table, flipping direction when already active.
func (s *State) ToggleMemorySort(col MemorySortColumn) {
	if s == nil {
		return
	}
	if col < MemorySortBytes || col > MemorySortKind {
		col = MemorySortBytes
	}
	s.mu.Lock()
	if s.memorySortCol == col {
		s.memorySortDesc = !s.memorySortDesc
	} else {
		s.memorySortCol = col
		s.memorySortDesc = col == MemorySortBytes
	}
	s.seq++
	s.mu.Unlock()
	s.host.Notify()
}

// SetMemoryKindFilter filters the per-asset memory table to kind ("" for all, or "image", "atlas", "audio", "other").
func (s *State) SetMemoryKindFilter(kind string) {
	if s == nil {
		return
	}
	kind = strings.ToLower(strings.TrimSpace(kind))
	switch kind {
	case "", "image", "atlas", "audio", "other":
	default:
		kind = ""
	}
	s.mu.Lock()
	changed := s.memoryKindFilter != kind
	if changed {
		s.memoryKindFilter = kind
		s.seq++
	}
	s.mu.Unlock()
	if changed {
		s.host.Notify()
	}
}

// SetMemorySearch sets the search query filtering the per-asset memory table.
func (s *State) SetMemorySearch(query string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	changed := s.memorySearch != query
	if changed {
		s.memorySearch = query
		s.seq++
	}
	s.mu.Unlock()
	if changed {
		s.host.Notify()
	}
}

func memoryAssetsRightPanel(cx *core.Scope, st *State, p theme.Palette, snap *core.Memo[Snapshot]) core.Node {
	sortHeader := func(testID, title string, col MemorySortColumn, width core.Length, align core.TextAlign, grow bool) core.Node {
		style := core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			Height:         core.Pt(22),
			CornerRadius:   4,
			Padding:        core.Symmetric(0, 4),
			Hover:          &core.Style{Background: p.Panel},
			FocusVisible:   p.FocusRing(-2),
			FlexShrink:     core.NoShrink,
			JustifyContent: core.JustifyEnd,
		}
		if grow {
			style.FlexGrow = 1
			style.FlexShrink = core.Shrink(1)
			style.MinWidth = core.Pt(0)
			style.JustifyContent = core.JustifyStart
		} else {
			style.Width = width
		}
		return core.View{
			TestID: testID,
			Role:   core.RoleButton,
			Label:  st.host.T("profiler.memory.sortLabel", l10n.Param("column", title)),
			Style:  style,
			OnPress: func(core.PressEvent) {
				st.ToggleMemorySort(col)
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string {
						s := snap.Get()
						if s.MemorySortColumn != col {
							return title
						}
						if s.MemorySortDesc {
							return title + " ▼"
						}
						return title + " ▲"
					},
					StyleFunc: func() core.Style {
						fg := p.TextFaint
						if snap.Get().MemorySortColumn == col {
							fg = p.TextPrimary
						}
						return core.Style{
							FontSize:   10.5,
							FontWeight: core.FontWeightSemibold,
							Color:      fg,
							TextAlign:  align,
						}
					},
				},
			},
		}
	}

	kindChip := func(testID, kindKey, labelKey string) core.Node {
		return core.View{
			TestID: testID,
			Role:   core.RoleButton,
			Label:  st.host.T(labelKey),
			StyleFunc: func() core.Style {
				active := snap.Get().MemoryKindFilter == kindKey
				bg := p.Panel
				border := p.Line
				if active {
					bg = p.LineRaised
					border = p.Accent.Fg
				}
				return core.Style{
					Height:       core.Pt(22),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Padding:      core.Symmetric(0, 8),
					CornerRadius: 11,
					Background:   bg,
					BorderWidth:  1,
					BorderColor:  border,
					Hover:        &core.Style{Background: p.LineRaised},
					FocusVisible: p.FocusRing(-2),
				}
			},
			OnPress: func(core.PressEvent) {
				st.SetMemoryKindFilter(kindKey)
			},
			Children: []core.Node{
				core.Text{
					Content: st.host.T(labelKey),
					StyleFunc: func() core.Style {
						fg := p.TextMuted
						if snap.Get().MemoryKindFilter == kindKey {
							fg = p.TextPrimary
						}
						return core.Style{FontSize: 10.5, FontWeight: core.FontWeightMedium, Color: fg}
					},
				},
			},
		}
	}

	searchInput := ui.Input{
		TestID:      "profiler-memory-search",
		Label:       st.host.T("profiler.memory.searchLabel"),
		Placeholder: st.host.T("profiler.memory.searchPlaceholder"),
		Value: func() string {
			return snap.Get().MemorySearch
		},
		OnChange: func(v string) {
			st.SetMemorySearch(v)
		},
		Style: core.Style{
			FlexGrow: 1,
			MinWidth: core.Pt(0),
		},
	}
	if st.host.InputField != nil {
		searchInput = st.host.InputField(cx, searchInput)
	}

	rowsView := core.Dynamic(func(cx *core.Scope) core.Node {
		s := snap.Get()
		if s.MemoryAssets == nil || !s.MemoryAssets.Configured || s.MemoryAssets.TotalAssets == 0 {
			msg := st.host.T("profiler.memory.empty")
			if !s.Connected {
				msg = st.host.T("profiler.memory.disconnected")
			}
			return core.Text{
				TestID:  "profiler-memory-empty",
				Content: msg,
				Style:   core.Style{FontSize: 11.5, Color: p.TextFaint, Padding: core.Symmetric(8, 0)},
			}
		}
		if len(s.MemoryAssets.Assets) == 0 {
			return core.Text{
				TestID:  "profiler-memory-nomatch",
				Content: st.host.T("profiler.memory.noMatch"),
				Style:   core.Style{FontSize: 11.5, Color: p.TextFaint, Padding: core.Symmetric(8, 0)},
			}
		}

		maxBytes := int64(1)
		for _, a := range s.MemoryAssets.Assets {
			if a.Bytes > maxBytes {
				maxBytes = a.Bytes
			}
		}

		rows := make([]core.Node, 0, len(s.MemoryAssets.Assets))
		for i, a := range s.MemoryAssets.Assets {
			pct := float32(math.Min(100, math.Max(3, (float64(a.Bytes)/float64(maxBytes))*100)))
			barCol := p.Changed.Fg
			if a.Domain == "vram" {
				barCol = p.Accent.Fg
			}
			kindBadge := strings.ToUpper(a.Kind)
			if a.Domain == "vram" {
				kindBadge += " · VRAM"
			} else if a.Domain == "ram" {
				kindBadge += " · RAM"
			}
			rows = append(rows, core.View{
				TestID: fmt.Sprintf("profiler-memory-asset-%d", i),
				Style: core.Style{
					Height:       core.Pt(26),
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          6,
					Padding:      core.Symmetric(0, 6),
					CornerRadius: 6,
					Background:   p.Panel,
				},
				Children: []core.Node{
					core.Text{
						Content: a.Name,
						Style: core.Style{
							FontFamily: core.FontMonospace,
							FontSize:   11,
							Color:      p.TextPrimary,
							FlexGrow:   1,
							FlexShrink: core.Shrink(1),
							MinWidth:   core.Pt(0),
							Overflow:   core.Hidden,
						},
					},
					core.Text{
						Content: a.Group,
						Style: core.Style{
							FontFamily: core.FontMonospace,
							FontSize:   10.5,
							Color:      p.TextMuted,
							Width:      core.Pt(64),
							FlexShrink: core.NoShrink,
							Overflow:   core.Hidden,
						},
					},
					core.Text{
						Content: kindBadge,
						Style: core.Style{
							FontFamily: core.FontMonospace,
							FontSize:   10,
							Color:      barCol,
							Width:      core.Pt(78),
							FlexShrink: core.NoShrink,
							Overflow:   core.Hidden,
						},
					},
					core.View{
						Style: core.Style{
							Width:        core.Pt(36),
							FlexShrink:   core.NoShrink,
							Height:       core.Pt(5),
							CornerRadius: 2.5,
							Background:   p.LineRaised,
							Overflow:     core.Hidden,
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Width:        core.Pct(pct),
									Height:       core.Pct(100),
									CornerRadius: 2.5,
									Background:   barCol,
								},
							},
						},
					},
					core.Text{
						Content: formatBytes(a.Bytes),
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontSize:    11,
							FontVariant: core.FontTabularNums,
							Color:       p.TextPrimary,
							Width:       core.Pt(66),
							FlexShrink:  core.NoShrink,
							TextAlign:   core.TextAlignRight,
						},
					},
					core.Text{
						Content: fmt.Sprintf("%.1f%%", a.Share),
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontSize:    10.5,
							FontVariant: core.FontTabularNums,
							Color:       p.TextFaint,
							Width:       core.Pt(38),
							FlexShrink:  core.NoShrink,
							TextAlign:   core.TextAlignRight,
						},
					},
				},
			})
		}
		return core.View{
			TestID:   "profiler-memory-assets-table",
			Style:    core.Style{Gap: 3},
			Children: rows,
		}
	})

	return core.View{
		TestID: "profiler-memory-assets-panel",
		Style: core.Style{
			Width:        core.Pt(480),
			FlexShrink:   core.NoShrink,
			Background:   p.Raised,
			CornerRadius: 8,
			BorderWidth:  1,
			BorderColor:  p.LineRaised,
			Padding:      core.Symmetric(8, 12),
			Gap:          6,
			Overflow:     core.Hidden,
		},
		Children: []core.Node{
			// Header row: title + VRAM/RAM summary.
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            8,
				},
				Children: []core.Node{
					core.Text{
						TestID: "profiler-memory-assets-title",
						ContentFunc: func() string {
							s := snap.Get()
							count := 0
							if s.MemoryAssets != nil {
								count = s.MemoryAssets.MatchedAssets
							}
							return st.host.T("profiler.memory.assetsTitle", l10n.Param("count", count))
						},
						Style: core.Style{
							FontSize:   11,
							FontWeight: core.FontWeightSemibold,
							Color:      p.TextFaint,
						},
					},
					core.Text{
						TestID: "profiler-memory-domain-summary",
						ContentFunc: func() string {
							s := snap.Get()
							if s.MemoryAssets == nil || !s.MemoryAssets.Configured {
								return ""
							}
							return st.host.T("profiler.memory.domainSummary",
								l10n.Param("vram", formatBytes(s.MemoryAssets.VRAMBytes)),
								l10n.Param("ram", formatBytes(s.MemoryAssets.RAMBytes)),
							)
						},
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontSize:    10.5,
							FontVariant: core.FontTabularNums,
							Color:       p.TextMuted,
						},
					},
				},
			},
			// Filter bar: kind chips + specInputField search.
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        6,
				},
				Children: []core.Node{
					kindChip("profiler-memory-filter-all", "", "profiler.memory.filter.all"),
					kindChip("profiler-memory-filter-image", "image", "profiler.memory.filter.image"),
					kindChip("profiler-memory-filter-atlas", "atlas", "profiler.memory.filter.atlas"),
					kindChip("profiler-memory-filter-audio", "audio", "profiler.memory.filter.audio"),
					kindChip("profiler-memory-filter-other", "other", "profiler.memory.filter.other"),
					searchInput,
				},
			},
			// Sortable column header row.
			core.View{
				Style: core.Style{
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Gap:         6,
					Padding:     core.Edges{Left: 6, Right: 6, Bottom: 4},
					Borders:     core.Edges{Bottom: 1},
					BorderColor: p.Line,
				},
				Children: []core.Node{
					sortHeader("profiler-memory-sort-name", st.host.T("profiler.memory.col.name"), MemorySortName, core.Pt(0), core.TextAlignLeft, true),
					sortHeader("profiler-memory-sort-group", st.host.T("profiler.memory.col.group"), MemorySortGroup, core.Pt(64), core.TextAlignLeft, false),
					sortHeader("profiler-memory-sort-kind", st.host.T("profiler.memory.col.kind"), MemorySortKind, core.Pt(78), core.TextAlignLeft, false),
					core.View{Style: core.Style{Width: core.Pt(36), FlexShrink: core.NoShrink}},
					sortHeader("profiler-memory-sort-bytes", st.host.T("profiler.memory.col.size"), MemorySortBytes, core.Pt(66), core.TextAlignRight, false),
					core.Text{
						Content: st.host.T("profiler.col.share"),
						Style: core.Style{
							FontSize:   10.5,
							FontWeight: core.FontWeightSemibold,
							Color:      p.TextFaint,
							Width:      core.Pt(38),
							FlexShrink: core.NoShrink,
							TextAlign:  core.TextAlignRight,
						},
					},
				},
			},
			ui.ScrollView{
				TestID:   "profiler-memory-assets-scroll",
				Style:    core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)},
				Children: []core.Node{rowsView},
			},
		},
	}
}
