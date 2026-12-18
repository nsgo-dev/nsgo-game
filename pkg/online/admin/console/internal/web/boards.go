package main

import (
	"net/http"
	"net/url"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin/console/internal/web/locales"
)

const boardsPath = "/admin/v1/leaderboard/boards"

// boardsPage lists the boards and a board's entries for a period, and deletes, hides and unhides an account's entries and resets a board.
func (a *app) boardsPage(cx *core.Scope) core.Node {
	boards := core.NewSignal[*struct {
		Boards []board `json:"boards"`
	}](cx, nil)
	selected := core.NewSignal(cx, "")
	periodID := core.NewSignal(cx, "")
	reload := func() { get(a, svcLeaderboard, boardsPath, nil, boards) }
	reload()
	return core.View{Style: core.Style{Gap: 16}, Children: []core.Node{
		pageTitle(locales.NavBoards(cx)),
		core.Dynamic(func(cx *core.Scope) core.Node {
			b := boards.Get()
			if b == nil {
				return muted(cx, locales.Loading(cx))
			}
			if len(b.Boards) == 0 {
				return muted(cx, locales.NoBoards(cx))
			}
			nodes := []core.Node{header(cx, locales.ColBoard(cx), locales.ColReset(cx), locales.ColEntries(cx), locales.ColHidden(cx), "")}
			for _, bd := range b.Boards {
				bd := bd
				actions := []core.Node{small(locales.Entries(cx), "board-"+bd.Name, ui.ButtonOutline, func() {
					periodID.Set("")
					selected.Set(bd.Name)
				})}
				if a.can(svcLeaderboard, "leaderboard.reset") {
					actions = append(actions, small(locales.Reset(cx), "reset-"+bd.Name, ui.ButtonDanger, func() {
						a.ask(&confirmation{title: locales.ResetBoard(cx, bd.Name), description: locales.ResetDetail(cx, bd.Name), action: locales.Reset(cx), run: func(reason, _ string) {
							a.run(svcLeaderboard, request{method: http.MethodPost, path: boardsPath + "/" + url.PathEscape(bd.Name) + "/reset", reason: reason}, nil, func(err error) {
								if err != nil {
									a.fail(err)
									return
								}
								a.notice.Set(locales.BoardReset(cx, bd.Name))
								reload()
							})
						}})
					}))
				}
				nodes = append(nodes, cells(cx, []string{bd.Name, bd.Reset, strconv.Itoa(bd.Current.Entries), strconv.Itoa(bd.Hidden)}, actions...))
			}
			return section(cx, locales.BoardsSection(cx), nodes...)
		}),
		core.Dynamic(func(cx *core.Scope) core.Node {
			name := selected.Get()
			if name == "" {
				return core.Group{}
			}
			var bd *board
			if b := boards.GetUntracked(); b != nil {
				for i := range b.Boards {
					if b.Boards[i].Name == name {
						bd = &b.Boards[i]
					}
				}
			}
			if bd == nil {
				return core.Group{}
			}
			return a.boardEntries(cx, *bd, periodID, reload)
		}),
	}}
}

// boardEntries shows one board's entries for the period periodID names, the current one when empty.
func (a *app) boardEntries(cx *core.Scope, bd board, periodID *core.Signal[string], reloadBoards func()) core.Node {
	path := boardsPath + "/" + url.PathEscape(bd.Name)
	periods := []core.Node{small(locales.CurrentPeriod(cx), "period-current", ui.ButtonGhost, func() { periodID.Set("") })}
	for _, p := range bd.Previous {
		p := p
		periods = append(periods, small(p.ID, "period-"+p.ID, ui.ButtonGhost, func() { periodID.Set(p.ID) }))
	}
	return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
		row(periods...),
		core.Dynamic(func(cx *core.Scope) core.Node {
			pid := periodID.Get()
			page := core.NewSignal[*boardPage](cx, nil)
			reload := func() {
				get(a, svcLeaderboard, path+"/entries", map[string]string{"period": pid, "limit": "100"}, page)
			}
			reload()
			return core.Dynamic(func(cx *core.Scope) core.Node {
				p := page.Get()
				if p == nil {
					return muted(cx, locales.Loading(cx))
				}
				title := locales.EntriesSection(cx, bd.Name, p.Period.ID)
				if len(p.Entries) == 0 {
					return section(cx, title, muted(cx, locales.NoEntries(cx)))
				}
				nodes := []core.Node{header(cx, locales.ColRank(cx), locales.ColAccount(cx), locales.ColScore(cx), locales.ColStatus(cx), "")}
				for _, e := range p.Entries {
					e := e
					var actions []core.Node
					if a.can(svcLeaderboard, "leaderboard.delete") {
						actions = append(actions, small(locales.Delete(cx), "delete-entry-"+e.Account, ui.ButtonDanger, func() {
							period := pid
							if period == "" {
								period = "current"
							}
							a.ask(&confirmation{title: locales.DeleteEntry(cx), description: locales.DeleteEntryDetail(cx, e.Account, bd.Name, p.Period.ID), action: locales.Delete(cx), run: func(reason, _ string) {
								a.run(svcLeaderboard, request{method: http.MethodDelete, path: path + "/entries/" + url.PathEscape(e.Account), query: url.Values{"period": {period}}, reason: reason}, nil, func(err error) {
									if err != nil {
										a.fail(err)
										return
									}
									a.notice.Set(locales.EntryDeleted(cx, e.Account, bd.Name))
									reload()
									reloadBoards()
								})
							}})
						}))
					}
					if a.can(svcLeaderboard, "leaderboard.hide") {
						if e.Hidden {
							actions = append(actions, small(locales.Unhide(cx), "unhide-"+e.Account, ui.ButtonOutline, func() {
								a.ask(&confirmation{title: locales.Unhide(cx), description: locales.UnhideDetail(cx, e.Account, bd.Name), action: locales.Unhide(cx), run: func(reason, _ string) {
									a.boardAction(cx, path+"/unhide", reason, map[string]string{"account": e.Account}, locales.Unhidden(cx, e.Account, bd.Name), reload, reloadBoards)
								}})
							}))
						} else {
							actions = append(actions, small(locales.Hide(cx), "hide-"+e.Account, ui.ButtonOutline, func() {
								a.ask(&confirmation{title: locales.Hide(cx), description: locales.HideDetail(cx, e.Account, bd.Name), action: locales.Hide(cx), until: true, run: func(reason, until string) {
									a.boardAction(cx, path+"/hide", reason, map[string]string{"account": e.Account, "reason": reason, "until": until}, locales.HiddenNotice(cx, e.Account, bd.Name), reload, reloadBoards)
								}})
							}))
						}
					}
					status := ""
					if e.Hidden {
						status = locales.HiddenState(cx)
					}
					nodes = append(nodes, cells(cx, []string{strconv.Itoa(e.Rank), e.Account, strconv.FormatInt(e.Score, 10), status}, actions...))
				}
				return section(cx, title, nodes...)
			})
		}),
	}}
}

// boardAction posts body to path and reloads the entries and the boards.
func (a *app) boardAction(cx *core.Scope, path, reason string, body map[string]string, done string, reload, reloadBoards func()) {
	if body["until"] == "" {
		delete(body, "until")
	}
	a.run(svcLeaderboard, request{method: http.MethodPost, path: path, reason: reason, body: body}, nil, func(err error) {
		if err != nil {
			a.fail(err)
			return
		}
		a.notice.Set(done)
		reload()
		reloadBoards()
	})
}
