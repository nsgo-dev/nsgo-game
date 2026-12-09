package launcher

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// Launcher palette tokens updated dynamically by applyPalette for dark and light modes.
var (
	paletteDark = true

	colClear core.Color

	colBg           = core.RGB(0x0B0D12)
	colSidebar      = core.RGB(0x0D1016)
	colStatusBar    = core.RGB(0x08090D)
	colSurface      = core.RGB(0x10131A)
	colField        = core.RGB(0x141925)
	colFieldHover   = core.RGB(0x1B2233)
	colBtn          = core.RGB(0x1A1F2B)
	colBtnHover     = core.RGB(0x252C3D)
	colNavActive    = core.RGB(0x1C212C)
	colNavHover     = core.RGB(0x151A24)
	colRowHover     = core.RGB(0x151923)
	colTabActive    = core.RGB(0x1F2738)
	colAvatarBg     = core.RGB(0x232A3A)
	colAvatarRim    = core.RGB(0x34507A)
	colBorder       = core.RGB(0x1C212C)
	colCardBorder   = core.RGB(0x1F2430)
	colHoverCardRim = core.RGB(0x364156)
	colRowBorder    = core.RGB(0x1A1F2B)
	colFieldRim     = core.RGB(0x262C39)
	colBtnRim       = core.RGB(0x2E3647)

	colAccent      = core.RGB(0x2563EB)
	colAccentHover = core.RGB(0x3B82F6)
	colAccentText  = core.RGB(0x7DB9FF)
	colLive        = core.RGB(0x3DDC84)
	colWarn        = core.RGB(0xFFD27F)
	colWarnDot     = core.RGB(0xFFC14D)
	colDanger      = core.RGB(0xFF5C7A)
	colDangerText  = core.RGB(0xFF8BA0)
	colDangerFill  = core.RGB(0xC4314B)
	colDangerHover = core.RGB(0xDC3A56)
	colIdleDot     = core.RGB(0x4A5263)

	colWhite      = core.RGB(0xFFFFFF)
	colActiveText = core.RGB(0xFFFFFF)
	colText       = core.RGB(0xEEF1F6)
	colBody       = core.RGB(0xC3CAD6)
	colSecondary  = core.RGB(0xA9B2C1)
	colMuted      = core.RGB(0x8590A2)
	colFaint      = core.RGB(0x5C6578)

	colScrim = core.RGBA(0x05070C, 0.78)
)

func themeAppearance(mode ThemeMode) core.Appearance {
	switch mode.Effective() {
	case ThemeLight:
		return core.AppearanceLight
	case ThemeSystem:
		return core.AppearanceSystem
	default:
		return core.AppearanceDark
	}
}

func applyPalette(dark bool) {
	if paletteDark == dark {
		return
	}
	paletteDark = dark
	if dark {
		colBg = core.RGB(0x0B0D12)
		colSidebar = core.RGB(0x0D1016)
		colStatusBar = core.RGB(0x08090D)
		colSurface = core.RGB(0x10131A)
		colField = core.RGB(0x141925)
		colFieldHover = core.RGB(0x1B2233)
		colBtn = core.RGB(0x1A1F2B)
		colBtnHover = core.RGB(0x252C3D)
		colNavActive = core.RGB(0x1C212C)
		colNavHover = core.RGB(0x151A24)
		colRowHover = core.RGB(0x151923)
		colTabActive = core.RGB(0x1F2738)
		colAvatarBg = core.RGB(0x232A3A)
		colAvatarRim = core.RGB(0x34507A)
		colBorder = core.RGB(0x1C212C)
		colCardBorder = core.RGB(0x1F2430)
		colHoverCardRim = core.RGB(0x364156)
		colRowBorder = core.RGB(0x1A1F2B)
		colFieldRim = core.RGB(0x262C39)
		colBtnRim = core.RGB(0x2E3647)

		colAccent = core.RGB(0x2563EB)
		colAccentHover = core.RGB(0x3B82F6)
		colAccentText = core.RGB(0x7DB9FF)
		colLive = core.RGB(0x3DDC84)
		colWarn = core.RGB(0xFFD27F)
		colWarnDot = core.RGB(0xFFC14D)
		colDanger = core.RGB(0xFF5C7A)
		colDangerText = core.RGB(0xFF8BA0)
		colDangerFill = core.RGB(0xC4314B)
		colDangerHover = core.RGB(0xDC3A56)
		colIdleDot = core.RGB(0x4A5263)

		colActiveText = core.RGB(0xFFFFFF)
		colText = core.RGB(0xEEF1F6)
		colBody = core.RGB(0xC3CAD6)
		colSecondary = core.RGB(0xA9B2C1)
		colMuted = core.RGB(0x8590A2)
		colFaint = core.RGB(0x5C6578)
		colScrim = core.RGBA(0x05070C, 0.78)
		return
	}

	// Crisp neutral light studio palette (WCAG AA+ contrast on white/slate surfaces).
	colBg = core.RGB(0xF6F8FA)
	colSidebar = core.RGB(0xEEF1F5)
	colStatusBar = core.RGB(0xE9EDF3)
	colSurface = core.RGB(0xFFFFFF)
	colField = core.RGB(0xF1F4F8)
	colFieldHover = core.RGB(0xE6ECF4)
	colBtn = core.RGB(0xE8EDF4)
	colBtnHover = core.RGB(0xDCE3EE)
	colNavActive = core.RGB(0xE1E7F0)
	colNavHover = core.RGB(0xE6ECF4)
	colRowHover = core.RGB(0xF8FAFC)
	colTabActive = core.RGB(0xE2E8F0)
	colAvatarBg = core.RGB(0xDBEAFE)
	colAvatarRim = core.RGB(0x93C5FD)
	colBorder = core.RGB(0xDCE2EC)
	colCardBorder = core.RGB(0xD8DFE9)
	colHoverCardRim = core.RGB(0x94A3B8)
	colRowBorder = core.RGB(0xE6EBF2)
	colFieldRim = core.RGB(0xCBD5E1)
	colBtnRim = core.RGB(0xC2CDDC)

	colAccent = core.RGB(0x2563EB)
	colAccentHover = core.RGB(0x1D4ED8)
	colAccentText = core.RGB(0x1D4ED8)
	colLive = core.RGB(0x15803D)
	colWarn = core.RGB(0xB45309)
	colWarnDot = core.RGB(0xD97706)
	colDanger = core.RGB(0xDC2626)
	colDangerText = core.RGB(0xB91C1C)
	colDangerFill = core.RGB(0xDC2626)
	colDangerHover = core.RGB(0xB91C1C)
	colIdleDot = core.RGB(0x94A3B8)

	colActiveText = core.RGB(0x0F172A)
	colText = core.RGB(0x0F172A)
	colBody = core.RGB(0x334155)
	colSecondary = core.RGB(0x475569)
	colMuted = core.RGB(0x64748B)
	colFaint = core.RGB(0x94A3B8)
	colScrim = core.RGBA(0x0F172A, 0.42)
}

const monoFont = "JetBrains Mono, ui-monospace, Menlo, monospace"

// Shared compact helper components for consistent dark studio styling.

func statusDot(c core.Color, size core.Points) core.Node {
	return core.View{
		Style: core.Style{
			Width:        core.Pt(size),
			Height:       core.Pt(size),
			CornerRadius: size / 2,
			Background:   c,
			FlexShrink:   core.Shrink(0),
		},
	}
}

func badgePill(text string, bg, fg core.Color, mono bool) core.Node {
	st := core.Style{
		FontSize:   11,
		FontWeight: 600,
		Color:      fg,
	}
	if mono {
		st.FontFamily = monoFont
	}
	return core.View{
		Style: core.Style{
			Background:     bg,
			CornerRadius:   4,
			Padding:        core.Symmetric(2, 8),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			FlexShrink:     core.Shrink(0),
		},
		Children: []core.Node{
			core.Text{Content: text, Style: st},
		},
	}
}

func studioBtn(testID, text string, icon func() *core.SVG, bg, fg, rim core.Color, h core.Points, padH core.Points, fontSize core.Points, weight core.FontWeight, onPress func()) core.Node {
	return studioBtnSized(testID, text, icon, bg, fg, rim, 0, h, padH, fontSize, weight, onPress)
}

func studioBtnWidth(testID, text string, bg, fg, rim core.Color, w, h, fontSize core.Points, weight core.FontWeight, onPress func()) core.Node {
	return studioBtnSized(testID, text, nil, bg, fg, rim, w, h, 8, fontSize, weight, onPress)
}

func studioBtnSized(testID, text string, icon func() *core.SVG, bg, fg, rim core.Color, w, h, padH, fontSize core.Points, weight core.FontWeight, onPress func()) core.Node {
	kids := make([]core.Node, 0, 2)
	if icon != nil {
		if svg := icon(); svg != nil {
			kids = append(kids, core.Icon{
				SVG:   svg,
				Style: core.Style{Width: core.Pt(14), Height: core.Pt(14), Color: fg},
			})
		}
	}
	if text != "" {
		kids = append(kids, core.Text{
			Content: text,
			Style: core.Style{
				FontSize:   fontSize,
				FontWeight: weight,
				Color:      fg,
			},
		})
	}
	st := core.Style{
		Direction:      core.Row,
		AlignItems:     core.AlignCenter,
		JustifyContent: core.JustifyCenter,
		Gap:            6,
		Height:         core.Pt(h),
		Padding:        core.Symmetric(0, padH),
		CornerRadius:   6,
		Background:     bg,
		FlexShrink:     core.Shrink(0),
		Cursor:         core.CursorPointer,
		Opacity:        core.Alpha(1),
		Transform:      core.Transform{Scale: 1},
		Transition:     trFast,
	}
	if w > 0 {
		st.Width = core.Pt(w)
	}
	if rim != colClear {
		st.BorderWidth = 1
		st.BorderColor = rim
	}
	if onPress != nil {
		hoverBg := hoverFillFor(bg)
		hoverSt := &core.Style{
			Background: hoverBg,
		}
		if rim == colBtnRim || rim == colFieldRim {
			hoverSt.BorderColor = colHoverCardRim
		} else if bg == colClear && rim == colClear {
			hoverSt.Background = colNavHover
		} else if hoverBg == bg {
			hoverSt.Opacity = core.Alpha(0.88)
		}
		st.Hover = hoverSt
		st.Active = &core.Style{
			Transform: core.Transform{Scale: 0.97},
			Opacity:   core.Alpha(0.90),
		}
	}
	var press func(core.PressEvent)
	if onPress != nil {
		press = func(core.PressEvent) { onPress() }
	}
	return base.Button{
		TestID:   testID,
		Label:    text,
		Style:    st,
		OnPress:  press,
		Children: kids,
	}
}

func navItemBtn(testID, text string, icon func() *core.SVG, active bool, h core.Points, onPress func()) core.Node {
	bg := colClear
	fg := colSecondary
	if active {
		bg = colNavActive
		fg = colActiveText
	}
	kids := make([]core.Node, 0, 2)
	if icon != nil {
		if svg := icon(); svg != nil {
			kids = append(kids, core.Icon{
				SVG:   svg,
				Style: core.Style{Width: core.Pt(15), Height: core.Pt(15), Color: fg},
			})
		}
	}
	kids = append(kids, core.Text{
		Content: text,
		Style: core.Style{
			FontSize:   13,
			FontWeight: 500,
			Color:      fg,
		},
	})
	var press func(core.PressEvent)
	if onPress != nil {
		press = func(core.PressEvent) { onPress() }
	}
	hoverBg := colNavHover
	if active {
		hoverBg = colNavActive
	}
	return base.Button{
		TestID: testID,
		Label:  text,
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyStart,
			Gap:            10,
			Width:          core.Pct(100),
			Height:         core.Pt(h),
			Padding:        core.Symmetric(0, 10),
			CornerRadius:   6,
			Background:     bg,
			Cursor:         core.CursorPointer,
			Opacity:        core.Alpha(1),
			Transform:      core.Transform{Scale: 1},
			Transition:     trFast,
			Hover:          &core.Style{Background: hoverBg},
			Active:         &core.Style{Transform: core.Transform{Scale: 0.985}, Opacity: core.Alpha(0.90)},
		},
		OnPress:  press,
		Children: kids,
	}
}

func primaryBtn(testID, text string, icon func() *core.SVG, h core.Points, onPress func()) core.Node {
	return studioBtn(testID, text, icon, colAccent, colWhite, colClear, h, 14, 13, 600, onPress)
}

func secondaryBtn(testID, text string, icon func() *core.SVG, h core.Points, onPress func()) core.Node {
	return studioBtn(testID, text, icon, colBtn, colText, colBtnRim, h, 14, 13, 500, onPress)
}

func ghostBtn(testID, text string, fg core.Color, h core.Points, onPress func()) core.Node {
	return studioBtn(testID, text, nil, colClear, fg, colClear, h, 10, 13, 500, onPress)
}

func outlineBtn(testID, text string, fg, border core.Color, h core.Points, onPress func()) core.Node {
	return studioBtn(testID, text, nil, colClear, fg, border, h, 14, 13, 500, onPress)
}

func cardBox(children ...core.Node) core.Node {
	return core.View{
		Style: core.Style{
			Width:        core.Pct(100),
			Background:   colSurface,
			BorderWidth:  1,
			BorderColor:  colCardBorder,
			CornerRadius: 8,
			Overflow:     core.Hidden,
			Transition:   trTheme,
		},
		Children: children,
	}
}

func textInputField(testID string, value func() string, placeholder string, mono bool, onChange func(string)) core.Node {
	st := core.Style{
		Height:       core.Pt(36),
		Background:   colField,
		Color:        colText,
		BorderWidth:  1,
		BorderColor:  colFieldRim,
		CornerRadius: 6,
		Padding:      core.Symmetric(0, 12),
		FontSize:     13,
		Transition:   trFast,
		Hover:        &core.Style{BorderColor: colHoverCardRim},
		Focus:        &core.Style{BorderColor: colAccent},
	}
	if mono {
		st.FontFamily = monoFont
	}
	return ui.Input{
		TestID:      testID,
		Value:       value,
		Placeholder: placeholder,
		Style:       st,
		OnChange:    onChange,
	}
}
