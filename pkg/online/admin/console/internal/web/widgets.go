package main

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin/console/internal/web/locales"
)

// maxReasonBytes is the longest reason the admin listeners accept in the reason header, in UTF-8 bytes once decoded (admin.MaxReasonBytes); the dialog refuses a longer one rather than let the call fail.
const maxReasonBytes = 500

// confirmation is a destructive action waiting for the operator to confirm it and give a reason, which goes into the audit record.
type confirmation struct {
	title       string
	description string
	action      string
	// until asks also for an end time, empty for none, as a suspension or a hiding takes.
	until bool
	run   func(reason, until string)
}

// ask opens the confirmation dialog for c.
func (a *app) ask(c *confirmation) { a.confirm.Set(c) }

// confirmDialog is the dialog every destructive action goes through: it names the action and runs it only with a reason.
func (a *app) confirmDialog() core.Node {
	cx := a.cx
	reason := core.NewSignal(cx, "")
	until := core.NewSignal(cx, "")
	closeDialog := func() {
		a.confirm.Set(nil)
		reason.Set("")
		until.Set("")
	}
	return ui.Dialog{
		Open: func() bool { return a.confirm.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			if c := a.confirm.Get(); c != nil {
				return c.title
			}
			return ""
		},
		DescriptionFunc: func() string {
			if c := a.confirm.Get(); c != nil {
				return c.description
			}
			return ""
		},
		TestID: "confirm-dialog",
		Children: []core.Node{
			ui.Input{Value: reason.Get, OnChange: reason.Set, Placeholder: locales.ReasonPlaceholder(cx), Label: locales.Reason(cx), TestID: "confirm-reason", Invalid: func() bool { return len(trimmed(reason.Get())) > maxReasonBytes }},
			core.Show{
				When: func() bool { return len(trimmed(reason.Get())) > maxReasonBytes },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{Content: locales.ReasonTooLong(cx, strconv.Itoa(maxReasonBytes)), Style: ui.TypeCaption, TestID: "confirm-reason-too-long"}
				},
			},
			core.Show{
				When: func() bool { c := a.confirm.Get(); return c != nil && c.until },
				Then: func(cx *core.Scope) core.Node {
					return ui.Input{Value: until.Get, OnChange: until.Set, Placeholder: locales.UntilPlaceholder(cx), Label: locales.Until(cx), TestID: "confirm-until"}
				},
			},
		},
		Footer: []core.Node{
			ui.Button{Text: locales.Cancel(cx), Variant: ui.ButtonOutline, OnPress: closeDialog, TestID: "confirm-cancel"},
			ui.Button{
				TextFunc: func() string {
					if c := a.confirm.Get(); c != nil {
						return c.action
					}
					return ""
				},
				Variant:  ui.ButtonDanger,
				Disabled: func() bool { n := len(trimmed(reason.Get())); return n == 0 || n > maxReasonBytes },
				TestID:   "confirm",
				OnPress: func() {
					c := a.confirm.GetUntracked()
					r, u := trimmed(reason.GetUntracked()), trimmed(until.GetUntracked())
					closeDialog()
					if c != nil && r != "" && len(r) <= maxReasonBytes {
						c.run(r, u)
					}
				},
			},
		},
	}
}

// section is a titled group of a page.
func section(cx *core.Scope, title string, children ...core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{Gap: 10, Padding: core.All(16), CornerRadius: 8, BorderWidth: 1, BorderColor: colors.Border(), Background: colors.Surface()}
		},
		Children: append([]core.Node{core.Text{Content: title, Style: ui.TypeTitle, Role: core.RoleHeader}}, children...),
	}
}

// pageTitle is a page's heading.
func pageTitle(title string) core.Node {
	return core.Text{Content: title, Style: ui.TypeHeading, Role: core.RoleHeader}
}

// row lays nodes out in a row.
func row(nodes ...core.Node) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap}, Children: nodes}
}

// grow wraps n so it takes the row's free space.
func grow(n core.Node) core.Node {
	return core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(120)}, Children: []core.Node{n}}
}

// cells is one row of a table: texts in equal columns, then its actions.
func cells(cx *core.Scope, texts []string, actions ...core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	var nodes []core.Node
	for _, t := range texts {
		nodes = append(nodes, core.Text{Content: t, Style: ui.TypeBody.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0)})})
	}
	nodes = append(nodes, actions...)
	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(6, 0), BorderColor: colors.Line()}
		},
		Children: nodes,
	}
}

// header is a table's column names.
func header(cx *core.Scope, names ...string) core.Node {
	colors := ui.ColorsOf(cx)
	var nodes []core.Node
	for _, n := range names {
		nodes = append(nodes, core.Text{Content: n, StyleFunc: func() core.Style {
			return ui.TypeCaption.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), Color: colors.Muted()})
		}})
	}
	return core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: nodes}
}

// muted is a line of secondary text.
func muted(cx *core.Scope, text string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Text{Content: text, StyleFunc: func() core.Style { return ui.TypeBody.Merge(core.Style{Color: colors.Muted()}) }}
}

// selectedVariant is the look of a button that picks one of several views: quietly filled while its view shows.
func selectedVariant(selected bool) ui.ButtonVariant {
	if selected {
		return ui.ButtonSecondary
	}
	return ui.ButtonGhost
}

// small is a compact button.
func small(text, testID string, variant ui.ButtonVariant, onPress func()) core.Node {
	return ui.Button{Text: text, Size: ui.SizeSmall, Variant: variant, TestID: testID, OnPress: onPress}
}

// field is a labelled text field bound to s.
func field(label, placeholder, testID string, s *core.Signal[string]) core.Node {
	return grow(ui.Input{Value: s.Get, OnChange: s.Set, Label: label, Placeholder: placeholder, TestID: testID})
}

// bytesText says n bytes in KiB or MiB.
func bytesText(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// get calls GET path on the service name and keeps the answer in into, or shows the error.
func get[T any](a *app, name, path string, query map[string]string, into *core.Signal[*T]) {
	var out T
	rq := request{method: http.MethodGet, path: path}
	if len(query) > 0 {
		rq.query = map[string][]string{}
		for k, v := range query {
			if v != "" {
				rq.query.Set(k, v)
			}
		}
	}
	a.run(name, rq, &out, func(err error) {
		if err != nil {
			a.fail(err)
			return
		}
		into.Set(&out)
	})
}

func trimmed(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}
