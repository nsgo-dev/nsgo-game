package main

import (
	"net/http"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin/console/internal/web/locales"
)

// signInRequest is what POST /admin/v1/session takes.
type signInRequest struct {
	Operator string `json:"operator"`
	Password string `json:"password"`
	TOTP     string `json:"totp"`
}

// signInForm signs the operator in to every service the console reaches and holds no session on yet. Each listener refuses a TOTP code another one accepted, so a service that refuses the code stays signed out until the operator signs in again with the next one.
func (a *app) signInForm(cx *core.Scope) core.Node {
	operator := core.NewSignal(cx, "")
	password := core.NewSignal(cx, "")
	totp := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	submit := func() {
		if busy.GetUntracked() || operator.GetUntracked() == "" || password.GetUntracked() == "" {
			return
		}
		var pending []string
		for _, name := range a.reachable() {
			if a.services[name].who.GetUntracked() == nil {
				pending = append(pending, name)
			}
		}
		if len(pending) == 0 {
			a.page.Set(pageDashboard)
			return
		}
		busy.Set(true)
		a.notice.Set("")
		req := signInRequest{Operator: trimmed(operator.GetUntracked()), Password: password.GetUntracked(), TOTP: trimmed(totp.GetUntracked())}
		var failed []string
		var next func(i int)
		next = func(i int) {
			if i == len(pending) {
				busy.Set(false)
				password.Set("")
				totp.Set("")
				if len(failed) > 0 {
					a.notice.Set(locales.SignInFailed(cx, joinNames(failed)))
					return
				}
				if a.page.GetUntracked() == pageSignIn {
					a.page.Set(pageDashboard)
				}
				return
			}
			s := a.services[pending[i]]
			var who identity
			a.run(s.name, request{method: http.MethodPost, path: sessionPath, body: req}, &who, func(err error) {
				if err != nil {
					failed = append(failed, s.name)
				} else {
					s.who.Set(&who)
				}
				next(i + 1)
			})
		}
		next(0)
	}
	return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
		ui.Input{Value: operator.Get, OnChange: operator.Set, Label: locales.Operator(cx), Placeholder: locales.Operator(cx), AutoComplete: core.AutoCompleteUsername, TestID: "operator"},
		ui.Input{Value: password.Get, OnChange: password.Set, Label: locales.Password(cx), Placeholder: locales.Password(cx), Masked: true, AutoComplete: core.AutoCompletePassword, TestID: "password", OnSubmit: func(string) { submit() }},
		ui.Input{Value: totp.Get, OnChange: totp.Set, Label: locales.Totp(cx), Placeholder: locales.TotpPlaceholder(cx), KeyboardType: core.KeyboardNumber, AutoComplete: core.AutoCompleteOneTimeCode, TestID: "totp", OnSubmit: func(string) { submit() }},
		ui.Button{Text: locales.SignIn(cx), BusyLabel: locales.SigningIn(cx), Busy: busy.Get, OnPress: submit, Style: core.Style{Width: core.Pct(100)}, TestID: "signin",
			Disabled: func() bool { return operator.Get() == "" || password.Get() == "" }},
	}}
}

// signInPage signs in to the services the console holds no session on yet, listing each service's state.
func (a *app) signInPage(cx *core.Scope) core.Node {
	nodes := []core.Node{pageTitle(locales.ServicesTitle(cx))}
	for _, name := range serviceOrder {
		s := a.services[name]
		nodes = append(nodes, core.Show{When: a.configured[name].Get, Then: func(cx *core.Scope) core.Node {
			return cells(cx, []string{serviceLabel(cx, name)}, core.Text{ContentFunc: func() string {
				if who := s.who.Get(); who != nil {
					return locales.ServiceSignedIn(cx, who.Operator, who.Role)
				}
				return locales.ServiceSignedOut(cx)
			}})
		}})
	}
	nodes = append(nodes, core.View{Style: core.Style{MaxWidth: core.Pt(360)}, Children: []core.Node{a.signInForm(cx)}})
	return core.View{Style: core.Style{Gap: 12}, Children: nodes}
}

// serviceLabel names a service for the operator.
func serviceLabel(cx *core.Scope, name string) string {
	switch name {
	case svcAccounts:
		return locales.ServiceAccounts(cx)
	case svcCloudsave:
		return locales.ServiceCloudsave(cx)
	case svcLeaderboard:
		return locales.ServiceLeaderboard(cx)
	case svcServer:
		return locales.ServiceServer(cx)
	}
	return name
}

func joinNames(names []string) string {
	out := ""
	for i, n := range names {
		if i > 0 {
			out += ", "
		}
		out += n
	}
	return out
}
