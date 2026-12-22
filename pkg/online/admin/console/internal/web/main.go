// Command web is the operator console of the self-hosted services, an NSGo web app that the admin listener of each service serves at /admin/; package console embeds its build, which go generate ./pkg/online/admin/console writes. It signs the operator in to each service's admin listener and calls their admin APIs from the browser with those sessions.
package main

import (
	"context"
	"net/http"
	"net/url"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin/console/internal/web/locales"
)

func main() { nsgo.Run(Root) }

// The console's pages.
const (
	pageDashboard = "dashboard"
	pageSignIn    = "signin"
	pagePlayers   = "players"
	pageSaves     = "saves"
	pageBoards    = "boards"
	pageServer    = "server"
	pageAudit     = "audit"
	pageOperators = "operators"
)

// app is the console's state.
type app struct {
	cx *core.Scope
	// loaded turns true once console.json has been read; failed holds why it could not be.
	loaded *core.Signal[bool]
	failed *core.Signal[string]
	title  *core.Signal[string]
	// home is the service whose listener serves the console.
	home     string
	services map[string]*service
	// configured turns true for each service the console reaches.
	configured map[string]*core.Signal[bool]
	page       *core.Signal[string]
	// notice is the last error or result, shown above the page.
	notice  *core.Signal[string]
	confirm *core.Signal[*confirmation]
	// player is the account the players page shows, empty for its search; saveAccount the one the cloud save page shows.
	player      *core.Signal[string]
	saveAccount *core.Signal[string]
}

// Root is the console's root view.
func Root(cx *core.Scope) core.Node {
	a := &app{
		cx:          cx,
		loaded:      core.NewSignal(cx, false),
		failed:      core.NewSignal(cx, ""),
		title:       core.NewSignal(cx, ""),
		services:    map[string]*service{},
		configured:  map[string]*core.Signal[bool]{},
		page:        core.NewSignal(cx, pageDashboard),
		notice:      core.NewSignal(cx, ""),
		confirm:     core.NewSignal[*confirmation](cx, nil),
		player:      core.NewSignal(cx, ""),
		saveAccount: core.NewSignal(cx, ""),
	}
	for _, name := range serviceOrder {
		a.services[name] = &service{name: name, who: core.NewSignal[*identity](cx, nil)}
		a.configured[name] = core.NewSignal(cx, false)
	}
	if pageOrigin == "" {
		if u, err := url.Parse(cx.AppURL()); err == nil && u.Host != "" {
			pageOrigin = u.Scheme + "://" + u.Host
		}
	}
	a.start()
	return a.view()
}

// start reads the console's configuration, then asks each service it reaches who is signed in, so a reload keeps the sessions.
func (a *app) start() {
	go func() {
		c, err := fetchConfig(context.Background())
		a.cx.Post(func() {
			if err != nil {
				a.failed.Set(locales.ConfigFailed(a.cx, err.Error()))
				return
			}
			a.title.Set(c.Title)
			a.home = c.Service
			for _, name := range serviceOrder {
				base, ok := c.Services[name]
				if !ok {
					continue
				}
				a.services[name].base = base
				a.configured[name].Set(true)
			}
			a.loaded.Set(true)
			for _, name := range a.reachable() {
				s := a.services[name]
				var who identity
				a.run(name, request{method: http.MethodGet, path: whoamiPath}, &who, func(err error) {
					if err == nil {
						s.who.Set(&who)
					}
				})
			}
		})
	}()
}

// reachable returns the services the console reaches, in serviceOrder.
func (a *app) reachable() []string {
	var out []string
	for _, name := range serviceOrder {
		if a.configured[name].GetUntracked() {
			out = append(out, name)
		}
	}
	return out
}

// run calls the admin API of the service name off the engine's goroutine and then calls done on it with the call's error; out receives the answer. A 401 signs the console out of that service, unless the console signed in to it again while the call was in flight: the 401 then answers the session the call was made with, or none, and not the one the console holds now.
func (a *app) run(name string, rq request, out any, done func(err error)) {
	s := a.services[name]
	sent := s.who.GetUntracked()
	if sent != nil {
		rq.csrf = sent.CSRF
	}
	go func() {
		err := s.do(context.Background(), rq, out)
		a.cx.Post(func() {
			if statusOf(err) == http.StatusUnauthorized && rq.path != sessionPath && s.who.GetUntracked() == sent {
				s.who.Set(nil)
			}
			done(err)
		})
	}()
}

// fail shows err above the page.
func (a *app) fail(err error) {
	a.notice.Set(locales.RequestFailed(a.cx, describe(a.cx, err)))
}

// describe says what went wrong with a call, in the operator's words where the error is one the admin API names.
func describe(cx *core.Scope, err error) string {
	switch statusOf(err) {
	case http.StatusUnauthorized:
		return locales.ErrUnauthorized(cx)
	case http.StatusForbidden:
		return locales.ErrForbidden(cx)
	case http.StatusNotFound:
		return locales.ErrNotFound(cx)
	}
	return err.Error()
}

// signedIn reports whether the console holds a session on any service.
func (a *app) signedIn() bool {
	for _, name := range serviceOrder {
		if a.services[name].who.Get() != nil {
			return true
		}
	}
	return false
}

// can reports whether the operator's session on the service name grants permission; it follows the session.
func (a *app) can(name, permission string) bool {
	return a.services[name].who.Get().can(permission)
}

// operator returns the signed-in operator's ID, from the first service with a session.
func (a *app) operator() string {
	for _, name := range serviceOrder {
		if who := a.services[name].who.Get(); who != nil {
			return who.Operator
		}
	}
	return ""
}

// signOut ends the console's session on every service.
func (a *app) signOut() {
	for _, name := range serviceOrder {
		s := a.services[name]
		if s.who.GetUntracked() == nil {
			continue
		}
		a.run(name, request{method: http.MethodDelete, path: sessionPath}, nil, func(error) { s.who.Set(nil) })
	}
	a.page.Set(pageDashboard)
	a.player.Set("")
	a.saveAccount.Set("")
}

func (a *app) view() core.Node {
	cx := a.cx
	colors := ui.ColorsOf(cx)
	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{Width: core.Pct(100), Height: core.Pct(100), FlexGrow: 1, FlexShrink: core.Shrink(1), Background: colors.Background(), Color: colors.Text()}
		},
		Children: []core.Node{
			core.Show{
				When: a.loaded.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.Show{When: a.signedIn, Then: a.shell, Else: a.signInScreen}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Padding: core.All(32)}, Children: []core.Node{
						core.Text{ContentFunc: func() string {
							if f := a.failed.Get(); f != "" {
								return f
							}
							return locales.Loading(cx)
						}, TestID: "loading"},
					}}
				},
			},
			a.confirmDialog(),
		},
	}
}

// signInScreen is the page an operator without a session sees.
func (a *app) signInScreen(cx *core.Scope) core.Node {
	return core.View{Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(24)}, Children: []core.Node{
		core.View{Style: core.Style{Width: core.Pt(360), Gap: 16}, Children: []core.Node{
			core.Text{ContentFunc: a.heading, Style: ui.TypeHeading, Role: core.RoleHeader},
			a.noticeBar(),
			a.signInForm(cx),
		}},
	}}
}

// heading is the console's title: console.yaml's, else "Operator console".
func (a *app) heading() string {
	if t := a.title.Get(); t != "" {
		return t
	}
	return locales.ConsoleTitle(a.cx)
}

// navItem is one entry of the navigation column.
type navItem struct {
	page    string
	label   string
	visible func() bool
}

func (a *app) navItems() []navItem {
	cx := a.cx
	return []navItem{
		{pageDashboard, locales.NavDashboard(cx), func() bool { return true }},
		{pagePlayers, locales.NavPlayers(cx), func() bool { return a.can(svcAccounts, "accounts.read") }},
		{pageSaves, locales.NavSaves(cx), func() bool { return a.can(svcCloudsave, "cloudsave.read") }},
		{pageBoards, locales.NavBoards(cx), func() bool { return a.can(svcLeaderboard, "leaderboard.read") }},
		{pageServer, locales.NavServer(cx), func() bool { return a.can(svcServer, "server.read") }},
		{pageAudit, locales.NavAudit(cx), func() bool { return len(a.auditServices()) > 0 }},
		{pageOperators, locales.NavOperators(cx), func() bool { return a.operatorsService() != "" }},
	}
}

// shell is the signed-in console: the navigation column, the header and the page.
func (a *app) shell(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	var nav []core.Node
	for _, item := range a.navItems() {
		item := item
		nav = append(nav, core.Show{When: item.visible, Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				return ui.Button{
					Text:   item.label,
					Size:   ui.SizeSmall,
					Style:  core.Style{Width: core.Pct(100), JustifyContent: core.JustifyStart},
					TestID: "nav-" + item.page,
					OnPress: func() {
						a.notice.Set("")
						a.page.Set(item.page)
					},
					Variant: selectedVariant(a.page.Get() == item.page),
				}
			})
		}})
	}
	return core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, FlexShrink: core.Shrink(1)}, Children: []core.Node{
		core.View{
			StyleFunc: func() core.Style {
				return core.Style{Width: core.Pt(200), Padding: core.All(12), Gap: 4, Background: colors.Surface(), BorderColor: colors.Border(), BorderWidth: 0}
			},
			Children: append([]core.Node{
				core.Text{ContentFunc: a.heading, Style: ui.TypeTitle.Merge(core.Style{Padding: core.Symmetric(8, 8)}), Role: core.RoleHeader},
			}, nav...),
		},
		core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Padding: core.Symmetric(10, 20)}, Children: []core.Node{
				core.View{Style: core.Style{FlexGrow: 1}},
				core.Text{ContentFunc: func() string { return locales.SignedInAs(cx, a.operator()) }, Style: core.Style{FontSize: 13}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
				ui.Button{Text: locales.SignOut(cx), Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: a.signOut, TestID: "signout"},
			}},
			core.View{Style: core.Style{Padding: core.Symmetric(0, 20)}, Children: []core.Node{a.noticeBar()}},
			ui.ScrollView{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)}, ContentStyle: core.Style{Padding: core.All(20), Gap: 16}, Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					switch a.page.Get() {
					case pageSignIn:
						return a.signInPage(cx)
					case pagePlayers:
						return a.playersPage(cx)
					case pageSaves:
						return a.savesPage(cx)
					case pageBoards:
						return a.boardsPage(cx)
					case pageServer:
						return a.serverPage(cx)
					case pageAudit:
						return a.auditPage(cx)
					case pageOperators:
						return a.operatorsPage(cx)
					}
					return a.dashboardPage(cx)
				}),
			}},
		}},
	}}
}

// noticeBar shows the last error or result until it is dismissed.
func (a *app) noticeBar() core.Node {
	cx := a.cx
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return a.notice.Get() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				StyleFunc: func() core.Style {
					return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Padding: core.Symmetric(8, 12), CornerRadius: 6, Background: colors.Inset()}
				},
				Children: []core.Node{
					core.Text{ContentFunc: a.notice.Get, Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)}, TestID: "notice"},
					ui.Button{Text: locales.Dismiss(cx), Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { a.notice.Set("") }},
				},
			}
		},
	}
}
