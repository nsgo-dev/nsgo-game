package main

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin/console/internal/web/locales"
)

const accountsPath = "/admin/v1/accounts"

// playersPage searches accounts and shows one: the search while no account is open.
func (a *app) playersPage(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		if id := a.player.Get(); id != "" {
			return a.playerDetail(cx, id)
		}
		return a.playerSearch(cx)
	})
}

func (a *app) playerSearch(cx *core.Scope) core.Node {
	query := core.NewSignal(cx, "")
	results := core.NewSignal[*accountPage](cx, nil)
	search := func() {
		get(a, svcAccounts, accountsPath, map[string]string{"q": trimmed(query.GetUntracked())}, results)
	}
	return core.View{Style: core.Style{Gap: 16}, Children: []core.Node{
		pageTitle(locales.NavPlayers(cx)),
		row(
			grow(ui.Input{Value: query.Get, OnChange: query.Set, Label: locales.SearchLabel(cx), Placeholder: locales.SearchPlaceholder(cx), TestID: "search", OnSubmit: func(string) { search() }}),
			ui.Button{Text: locales.Search(cx), OnPress: search, TestID: "search-button"},
		),
		core.Dynamic(func(cx *core.Scope) core.Node {
			page := results.Get()
			if page == nil {
				return core.Group{}
			}
			if len(page.Accounts) == 0 {
				return muted(cx, locales.NoAccounts(cx))
			}
			nodes := []core.Node{header(cx, locales.ColAccount(cx), locales.ColEmail(cx), locales.ColCreated(cx), locales.ColStatus(cx), "")}
			for _, acc := range page.Accounts {
				acc := acc
				nodes = append(nodes, cells(cx, []string{acc.ID, acc.Email, shortTime(acc.Created), suspensionText(cx, acc.Suspension)},
					small(locales.Open(cx), "open-"+acc.ID, ui.ButtonOutline, func() { a.player.Set(acc.ID) })))
			}
			return section(cx, locales.Results(cx), nodes...)
		}),
	}}
}

// suspensionText says whether an account is suspended.
func suspensionText(cx *core.Scope, s *suspension) string {
	if s == nil || !s.Active {
		return locales.Active(cx)
	}
	if s.Until != "" {
		return locales.SuspendedUntil(cx, shortTime(s.Until))
	}
	return locales.Suspended(cx)
}

// shortTime writes an RFC 3339 time to the minute.
func shortTime(t string) string {
	if len(t) >= 16 {
		return strings.Replace(t[:16], "T", " ", 1)
	}
	return t
}

func (a *app) playerDetail(cx *core.Scope, id string) core.Node {
	detail := core.NewSignal[*accountDetail](cx, nil)
	path := accountsPath + "/" + url.PathEscape(id)
	reload := func() { get(a, svcAccounts, path, nil, detail) }
	reload()
	act := func(rq request, done string) {
		a.run(svcAccounts, rq, nil, func(err error) {
			if err != nil {
				a.fail(err)
				return
			}
			a.notice.Set(done)
			reload()
		})
	}
	return core.View{Style: core.Style{Gap: 16}, Children: []core.Node{
		row(small(locales.Back(cx), "back", ui.ButtonGhost, func() { a.player.Set("") }), pageTitle(locales.PlayerTitle(cx, id))),
		core.Dynamic(func(cx *core.Scope) core.Node {
			d := detail.Get()
			if d == nil {
				return muted(cx, locales.Loading(cx))
			}
			var actions []core.Node
			if a.can(svcAccounts, "accounts.export") {
				actions = append(actions, small(locales.Export(cx), "export", ui.ButtonOutline, func() { a.exportAccount(id) }))
			}
			if a.can(svcAccounts, "accounts.delete") {
				actions = append(actions, small(locales.DeleteAccount(cx), "delete-account", ui.ButtonDanger, func() {
					a.ask(&confirmation{title: locales.DeleteAccount(cx), description: locales.DeleteAccountDetail(cx, id), action: locales.Delete(cx), run: func(reason, _ string) {
						a.run(svcAccounts, request{method: http.MethodDelete, path: path, reason: reason}, nil, func(err error) {
							if err != nil {
								a.fail(err)
								return
							}
							a.notice.Set(locales.AccountDeleted(cx, id))
							a.player.Set("")
						})
					}})
				}))
			}
			info := []core.Node{
				cells(cx, []string{locales.ColEmail(cx), d.Email}),
				cells(cx, []string{locales.ColCreated(cx), shortTime(d.Created)}),
				cells(cx, []string{locales.ColGuest(cx), yesNo(cx, d.Guest)}),
				row(actions...),
			}
			status := []core.Node{core.Text{Content: suspensionText(cx, d.Suspension), TestID: "suspension"}}
			if s := d.Suspension; s != nil && s.Active {
				status = append(status, muted(cx, locales.SuspensionDetail(cx, s.Reason, s.By, shortTime(s.Since))))
			}
			if a.can(svcAccounts, "accounts.suspend") {
				if d.Suspension != nil && d.Suspension.Active {
					status = append(status, row(small(locales.Unsuspend(cx), "unsuspend", ui.ButtonOutline, func() {
						a.ask(&confirmation{title: locales.Unsuspend(cx), description: locales.UnsuspendDetail(cx, id), action: locales.Unsuspend(cx), run: func(reason, _ string) {
							act(request{method: http.MethodDelete, path: path + "/suspend", reason: reason}, locales.Unsuspended(cx, id))
						}})
					})))
				} else {
					status = append(status, row(small(locales.Suspend(cx), "suspend", ui.ButtonDanger, func() {
						a.ask(&confirmation{title: locales.Suspend(cx), description: locales.SuspendDetail(cx, id), action: locales.Suspend(cx), until: true, run: func(reason, until string) {
							act(request{method: http.MethodPost, path: path + "/suspend", reason: reason, body: map[string]string{"reason": reason, "until": until}}, locales.SuspendedNotice(cx, id))
						}})
					})))
				}
			}
			idents := []core.Node{}
			if len(d.Identities) == 0 {
				idents = append(idents, muted(cx, locales.NoIdentities(cx)))
			}
			for _, ident := range d.Identities {
				ident := ident
				var unlink []core.Node
				if a.can(svcAccounts, "accounts.unlink") {
					unlink = append(unlink, small(locales.Unlink(cx), "unlink-"+ident.Provider, ui.ButtonOutline, func() { a.unlink(cx, id, path, ident.Provider, false, act) }))
				}
				idents = append(idents, cells(cx, []string{ident.Provider, ident.Subject}, unlink...))
			}
			sessions := []core.Node{muted(cx, locales.SessionCount(cx, len(d.Sessions)))}
			if a.can(svcAccounts, "accounts.revoke") && len(d.Sessions) > 0 {
				sessions = append(sessions, row(small(locales.RevokeSessions(cx), "revoke", ui.ButtonOutline, func() {
					a.ask(&confirmation{title: locales.RevokeSessions(cx), description: locales.RevokeDetail(cx, id), action: locales.Revoke(cx), run: func(reason, _ string) {
						act(request{method: http.MethodPost, path: path + "/sessions/revoke", reason: reason}, locales.Revoked(cx, id))
					}})
				})))
			}
			return core.View{Style: core.Style{Gap: 16}, Children: []core.Node{
				section(cx, locales.AccountSection(cx), info...),
				section(cx, locales.SuspensionSection(cx), status...),
				section(cx, locales.IdentitiesSection(cx), idents...),
				section(cx, locales.SessionsSection(cx), sessions...),
			}}
		}),
		core.Show{When: func() bool { return a.can(svcCloudsave, "cloudsave.read") }, Then: func(cx *core.Scope) core.Node { return a.playerSaves(cx, id) }},
		core.Show{When: func() bool { return a.can(svcLeaderboard, "leaderboard.read") }, Then: func(cx *core.Scope) core.Node { return a.playerScores(cx, id) }},
	}}
}

// unlink removes an identity after a confirmation, asking once more with force when it is the account's last way to sign in.
func (a *app) unlink(cx *core.Scope, id, path, provider string, force bool, act func(request, string)) {
	description := locales.UnlinkDetail(cx, provider, id)
	if force {
		description = locales.UnlinkLastDetail(cx, provider, id)
	}
	a.ask(&confirmation{title: locales.Unlink(cx), description: description, action: locales.Unlink(cx), run: func(reason, _ string) {
		rq := request{method: http.MethodPost, path: path + "/unlink", reason: reason, body: map[string]any{"provider": provider, "force": force}}
		a.run(svcAccounts, rq, nil, func(err error) {
			if statusOf(err) == http.StatusConflict && !force {
				a.unlink(cx, id, path, provider, true, act)
				return
			}
			if err != nil {
				a.fail(err)
				return
			}
			act(request{method: http.MethodGet, path: path}, locales.Unlinked(cx, provider, id))
		})
	}})
}

// exportAccount downloads an account's data export as a file.
func (a *app) exportAccount(id string) {
	var data []byte
	a.run(svcAccounts, request{method: http.MethodGet, path: accountsPath + "/" + url.PathEscape(id) + "/export"}, &data, func(err error) {
		if err != nil {
			a.fail(err)
			return
		}
		a.cx.SaveFile(core.SaveOptions{Name: "account-" + id + ".json", MIME: "application/json", Data: data}, func(bool, string, error) {})
	})
}

// playerSaves lists an account's cloud save slots.
func (a *app) playerSaves(cx *core.Scope, id string) core.Node {
	slots := core.NewSignal[*struct {
		Slots []saveVersion `json:"slots"`
	}](cx, nil)
	get(a, svcCloudsave, savesPath+"/accounts/"+url.PathEscape(id)+"/slots", nil, slots)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		s := slots.Get()
		nodes := []core.Node{}
		switch {
		case s == nil:
			nodes = append(nodes, muted(cx, locales.Loading(cx)))
		case len(s.Slots) == 0:
			nodes = append(nodes, muted(cx, locales.NoSlots(cx)))
		default:
			nodes = append(nodes, header(cx, locales.ColSlot(cx), locales.ColVersion(cx), locales.ColSize(cx), locales.ColCreated(cx)))
			for _, v := range s.Slots {
				nodes = append(nodes, cells(cx, []string{v.Slot, versionText(cx, v), bytesText(v.Size), shortTime(v.Created)}))
			}
		}
		nodes = append(nodes, row(small(locales.OpenSaves(cx), "open-saves", ui.ButtonOutline, func() {
			a.notice.Set("")
			a.saveAccount.Set(id)
			a.page.Set(pageSaves)
		})))
		return section(cx, locales.SavesSection(cx), nodes...)
	})
}

// playerScores lists an account's entries on each board's current period.
func (a *app) playerScores(cx *core.Scope, id string) core.Node {
	boards := core.NewSignal[*struct {
		Boards []board `json:"boards"`
	}](cx, nil)
	get(a, svcLeaderboard, boardsPath, nil, boards)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		b := boards.Get()
		if b == nil {
			return section(cx, locales.ScoresSection(cx), muted(cx, locales.Loading(cx)))
		}
		nodes := []core.Node{header(cx, locales.ColBoard(cx), locales.ColRank(cx), locales.ColScore(cx))}
		for _, bd := range b.Boards {
			nodes = append(nodes, a.playerScore(cx, bd.Name, id))
		}
		if len(b.Boards) == 0 {
			nodes = []core.Node{muted(cx, locales.NoBoards(cx))}
		}
		return section(cx, locales.ScoresSection(cx), nodes...)
	})
}

// playerScore is an account's entry on one board, or a dash when it has none.
func (a *app) playerScore(cx *core.Scope, boardName, id string) core.Node {
	entry := core.NewSignal[*boardPage](cx, nil)
	missing := core.NewSignal(cx, false)
	var page boardPage
	a.run(svcLeaderboard, request{method: http.MethodGet, path: boardsPath + "/" + url.PathEscape(boardName) + "/entries", query: url.Values{"account": {id}}}, &page, func(err error) {
		if err != nil {
			missing.Set(true)
			return
		}
		entry.Set(&page)
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		p := entry.Get()
		if p == nil || len(p.Entries) == 0 {
			if missing.Get() || p != nil {
				return cells(cx, []string{boardName, "-", "-"})
			}
			return cells(cx, []string{boardName, "", ""})
		}
		e := p.Entries[0]
		return cells(cx, []string{boardName, strconv.Itoa(e.Rank), strconv.FormatInt(e.Score, 10)})
	})
}

// yesNo says a boolean.
func yesNo(cx *core.Scope, v bool) string {
	if v {
		return locales.Yes(cx)
	}
	return locales.No(cx)
}
