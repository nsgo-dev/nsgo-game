package editor

import (
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

// PluginConsentDialogView renders the modal dialog asking the user to review and allow a script plugin's requested capabilities before the plugin runs. Consent is stored in per-user editor settings, never in game.yaml.
func PluginConsentDialogView(cx *core.Scope, ed *Editor, rev *core.Signal[uint64]) core.Node {
	isOpen := func() bool {
		_ = rev.Get()
		return ed.PluginConsentOpen()
	}
	onClose := bindDialogFocusRestore(cx, ed, isOpen)

	approve := func() {
		if err := ed.ApprovePluginConsent(); err != nil {
			ed.report(err)
		}
	}

	body := core.Dynamic(func(cx *core.Scope) core.Node {
		_ = rev.Get()
		pal := ed.Palette(cx)
		req := ed.PendingPluginConsent()
		if req == nil {
			return core.View{}
		}
		rows := make([]core.Node, 0, len(req.Capabilities)+1)
		if len(req.Capabilities) == 0 {
			rows = append(rows, core.Text{
				TestID:  "plugin-consent-empty",
				Content: ed.T("pluginConsent.noCapabilities"),
				Style:   core.Style{FontSize: 12, Color: pal.TextMuted},
			})
		} else {
			for _, capInfo := range req.Capabilities {
				items := []core.Node{
					core.Text{
						Content: capInfo.Name,
						Style:   core.Style{FontSize: 12, FontWeight: 600, Color: pal.TextPrimary},
					},
				}
				if capInfo.Doc != "" {
					items = append(items, core.Text{
						Content: capInfo.Doc,
						Style:   core.Style{FontSize: 11.5, Color: pal.TextMuted},
					})
				}
				rows = append(rows, core.View{
					TestID: "plugin-consent-cap-" + capInfo.Name,
					Style: core.Style{
						Padding:      core.Symmetric(6, 10),
						Gap:          2,
						CornerRadius: 6,
						Background:   pal.Raised,
						Borders:      core.All(1),
						BorderColor:  pal.Line,
					},
					Children: items,
				})
			}
		}
		rows = append(rows, core.Text{
			TestID:  "plugin-consent-note",
			Content: ed.T("pluginConsent.settingsNote"),
			Style:   core.Style{FontSize: 11, Color: pal.TextMuted},
		})
		return core.View{
			TestID:   "plugin-consent-body",
			Style:    core.Style{Gap: 8},
			Children: rows,
		}
	})

	return ui.Dialog{
		TestID: "plugin-consent-dialog",
		Open:   isOpen,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				ed.DeclinePluginConsent()
			}
		},
		OnClose:   onClose,
		OnConfirm: approve,
		TitleFunc: func() string {
			_ = rev.Get()
			req := ed.PendingPluginConsent()
			if req == nil {
				return ""
			}
			return ed.T("pluginConsent.title", l10n.Param("name", req.Plugin))
		},
		DescriptionFunc: func() string {
			_ = rev.Get()
			req := ed.PendingPluginConsent()
			if req == nil {
				return ""
			}
			return ed.T("pluginConsent.desc", l10n.Param("name", req.Plugin))
		},
		Children: []core.Node{body},
		Footer: []core.Node{
			ui.Button{
				TestID:  "plugin-consent-decline",
				Text:    ed.T("pluginConsent.decline"),
				Variant: ui.ButtonSecondary,
				OnPress: ed.DeclinePluginConsent,
			},
			ui.Button{
				TestID:  "plugin-consent-allow",
				Text:    ed.T("pluginConsent.allow"),
				Variant: ui.ButtonPrimary,
				OnPress: approve,
			},
		},
	}
}
