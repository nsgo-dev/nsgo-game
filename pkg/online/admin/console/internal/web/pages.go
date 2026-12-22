package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin/console/internal/web/locales"
)

// dashboardPage shows each service the console reaches: the session, readiness and metrics, the cloud save totals, the boards and the game server's runtime.
func (a *app) dashboardPage(cx *core.Scope) core.Node {
	nodes := []core.Node{pageTitle(locales.NavDashboard(cx))}
	for _, name := range serviceOrder {
		name := name
		nodes = append(nodes, core.Show{When: a.configured[name].Get, Then: func(cx *core.Scope) core.Node { return a.serviceCard(cx, name) }})
	}
	return core.View{Style: core.Style{Gap: 16}, Children: nodes}
}

func (a *app) serviceCard(cx *core.Scope, name string) core.Node {
	s := a.services[name]
	return core.Dynamic(func(cx *core.Scope) core.Node {
		who := s.who.Get()
		if who == nil {
			return section(cx, serviceLabel(cx, name), muted(cx, locales.ServiceSignedOut(cx)),
				row(small(locales.SignIn(cx), "signin-"+name, ui.ButtonOutline, func() { a.page.Set(pageSignIn) })))
		}
		nodes := []core.Node{muted(cx, locales.ServiceSignedIn(cx, who.Operator, who.Role))}
		if who.can("health.read") {
			nodes = append(nodes, a.healthView(cx, name))
		}
		switch name {
		case svcCloudsave:
			if who.can("cloudsave.read") {
				stats := core.NewSignal[*saveStats](cx, nil)
				get(a, name, savesPath+"/stats", nil, stats)
				nodes = append(nodes, core.Dynamic(func(cx *core.Scope) core.Node {
					if st := stats.Get(); st != nil {
						return core.Text{Content: locales.SaveStats(cx, int(st.Accounts), int(st.Slots), bytesText(st.Bytes))}
					}
					return core.Group{}
				}))
			}
		case svcLeaderboard:
			if who.can("leaderboard.read") {
				boards := core.NewSignal[*struct {
					Boards []board `json:"boards"`
				}](cx, nil)
				get(a, name, boardsPath, nil, boards)
				nodes = append(nodes, core.Dynamic(func(cx *core.Scope) core.Node {
					if b := boards.Get(); b != nil {
						return core.Text{Content: locales.BoardCount(cx, len(b.Boards))}
					}
					return core.Group{}
				}))
			}
		case svcServer:
			if who.can("server.read") {
				nodes = append(nodes, a.runtimeView(cx))
			}
		}
		return section(cx, serviceLabel(cx, name), nodes...)
	})
}

// healthView is a service's readiness and the totals of its metrics.
func (a *app) healthView(cx *core.Scope, name string) core.Node {
	report := core.NewSignal[*healthReport](cx, nil)
	var r healthReport
	a.run(name, request{method: "GET", path: "/admin/v1/health"}, &r, func(err error) {
		if err == nil {
			report.Set(&r)
		}
	})
	return core.Dynamic(func(cx *core.Scope) core.Node {
		h := report.Get()
		if h == nil {
			return core.Group{}
		}
		state := locales.Ready(cx)
		switch {
		case !h.Ready && h.Error != "":
			state = locales.NotReady(cx, h.Error)
		case !h.Ready:
			// The error is only for operators with health.read.detail.
			state = locales.NotReadyPlain(cx)
		}
		nodes := []core.Node{core.Text{Content: state, TestID: "ready-" + name}}
		for _, m := range metricTotals(h.Metrics) {
			nodes = append(nodes, cells(cx, []string{m.name, m.value}))
		}
		return core.View{Style: core.Style{Gap: 4}, Children: nodes}
	})
}

// metric is one metric family's total.
type metric struct{ name, value string }

// metricTotals sums each counter and gauge family of a Prometheus text exposition over its labels, leaving out histograms and summaries, in the order the families appear.
func metricTotals(text string) []metric {
	types := map[string]string{}
	sums := map[string]float64{}
	var order []string
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "# TYPE "); ok {
			if name, typ, ok := strings.Cut(rest, " "); ok {
				types[name] = strings.TrimSpace(typ)
			}
			continue
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name := line
		if i := strings.IndexAny(line, "{ "); i >= 0 {
			name = line[:i]
		}
		if t := types[name]; t != "counter" && t != "gauge" {
			continue
		}
		rest := strings.TrimPrefix(line, name)
		if i := strings.LastIndex(rest, "}"); i >= 0 {
			rest = rest[i+1:]
		}
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		v, err := strconv.ParseFloat(fields[0], 64)
		if err != nil {
			continue
		}
		if _, seen := sums[name]; !seen {
			order = append(order, name)
		}
		sums[name] += v
	}
	out := make([]metric, 0, len(order))
	for _, name := range order {
		out = append(out, metric{name, strconv.FormatFloat(sums[name], 'f', -1, 64)})
	}
	return out
}

// runtimeView is the game server's runtime snapshot.
func (a *app) runtimeView(cx *core.Scope) core.Node {
	info := core.NewSignal[*runtimeInfo](cx, nil)
	get(a, svcServer, "/admin/v1/runtime", nil, info)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		r := info.Get()
		if r == nil {
			return core.Group{}
		}
		return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
			cells(cx, []string{locales.Goroutines(cx), strconv.Itoa(r.Goroutines)}),
			cells(cx, []string{locales.Heap(cx), bytesText(int64(r.HeapInUse))}),
			cells(cx, []string{locales.GcCount(cx), strconv.FormatUint(uint64(r.NumGC), 10)}),
			cells(cx, []string{locales.GcPause(cx), (time.Duration(r.GCPauseTotalNs)).String()}),
		}}
	})
}

// serverPage shows the game server's runtime, matches, rooms and peers.
func (a *app) serverPage(cx *core.Scope) core.Node {
	generation := core.NewSignal(cx, 0)
	return core.View{Style: core.Style{Gap: 16}, Children: []core.Node{
		row(pageTitle(locales.NavServer(cx)), small(locales.Refresh(cx), "refresh", ui.ButtonOutline, func() { generation.Update(func(n int) int { return n + 1 }) })),
		core.Dynamic(func(cx *core.Scope) core.Node {
			generation.Get()
			matches := core.NewSignal[*[]liveMatch](cx, nil)
			rooms := core.NewSignal[*[]liveRoom](cx, nil)
			peers := core.NewSignal[*[]livePeer](cx, nil)
			get(a, svcServer, "/admin/v1/matches", nil, matches)
			get(a, svcServer, "/admin/v1/rooms", nil, rooms)
			get(a, svcServer, "/admin/v1/peers", nil, peers)
			return core.View{Style: core.Style{Gap: 16}, Children: []core.Node{
				section(cx, locales.RuntimeSection(cx), a.runtimeView(cx)),
				core.Dynamic(func(cx *core.Scope) core.Node {
					nodes := []core.Node{header(cx, locales.ColMatch(cx), locales.ColRate(cx), locales.ColTicks(cx), locales.ColOverruns(cx))}
					if m := matches.Get(); m != nil {
						for _, x := range *m {
							nodes = append(nodes, cells(cx, []string{x.Name, strconv.Itoa(x.Rate), strconv.FormatUint(x.Ticks, 10), strconv.FormatUint(x.Overruns, 10)}))
						}
					}
					return section(cx, locales.MatchesSection(cx), nodes...)
				}),
				core.Dynamic(func(cx *core.Scope) core.Node {
					nodes := []core.Node{header(cx, locales.ColRoom(cx), locales.ColState(cx), locales.ColMembers(cx), locales.ColCreated(cx))}
					if r := rooms.Get(); r != nil {
						for _, x := range *r {
							nodes = append(nodes, cells(cx, []string{strconv.FormatUint(x.ID, 10), x.State, strconv.Itoa(x.Members), shortTime(x.Created)}))
						}
					}
					return section(cx, locales.RoomsSection(cx), nodes...)
				}),
				core.Dynamic(func(cx *core.Scope) core.Node {
					nodes := []core.Node{header(cx, locales.ColPeer(cx), locales.ColRoom(cx), locales.ColInbox(cx))}
					if p := peers.Get(); p != nil {
						for _, x := range *p {
							nodes = append(nodes, cells(cx, []string{strconv.FormatUint(x.ID, 10), strconv.FormatUint(x.Room, 10), strconv.Itoa(x.Inbox)}))
						}
					}
					return section(cx, locales.PeersSection(cx), nodes...)
				}),
			}}
		}),
	}}
}

// auditServices returns the services whose audit log the operator may read.
func (a *app) auditServices() []string {
	var out []string
	for _, name := range serviceOrder {
		if a.can(name, "audit.read") {
			out = append(out, name)
		}
	}
	return out
}

// auditPage reads a service's audit log, filtered by actor, action and time.
func (a *app) auditPage(cx *core.Scope) core.Node {
	services := a.auditServices()
	if len(services) == 0 {
		return core.Group{}
	}
	svc := core.NewSignal(cx, services[0])
	actor := core.NewSignal(cx, "")
	action := core.NewSignal(cx, "")
	from := core.NewSignal(cx, "")
	to := core.NewSignal(cx, "")
	records := core.NewSignal[*[]auditRecord](cx, nil)
	next := core.NewSignal(cx, "")
	load := func(cursor string) {
		var page auditPage
		query := map[string][]string{}
		for k, v := range map[string]string{"actor": actor.GetUntracked(), "action": action.GetUntracked(), "from": from.GetUntracked(), "to": to.GetUntracked(), "cursor": cursor} {
			if v = trimmed(v); v != "" {
				query[k] = []string{v}
			}
		}
		a.run(svc.GetUntracked(), request{method: "GET", path: "/admin/v1/audit", query: query}, &page, func(err error) {
			if err != nil {
				a.fail(err)
				return
			}
			recs := page.Records
			if cursor != "" {
				if old := records.GetUntracked(); old != nil {
					recs = append(slices.Clone(*old), recs...)
				}
			}
			records.Set(&recs)
			next.Set(page.Next)
		})
	}
	picks := core.Dynamic(func(cx *core.Scope) core.Node {
		var nodes []core.Node
		for _, name := range services {
			name := name
			nodes = append(nodes, ui.Button{Text: serviceLabel(cx, name), Size: ui.SizeSmall, TestID: "audit-" + name,
				Variant: selectedVariant(svc.Get() == name), OnPress: func() {
					svc.Set(name)
					records.Set(nil)
					load("")
				}})
		}
		return row(nodes...)
	})
	load("")
	return core.View{Style: core.Style{Gap: 16}, Children: []core.Node{
		pageTitle(locales.NavAudit(cx)),
		picks,
		core.Text{ContentFunc: func() string { return locales.AuditOf(cx, serviceLabel(cx, svc.Get())) }, Style: core.Style{FontSize: 13}, StyleFunc: func() core.Style { return core.Style{Color: ui.ColorsOf(cx).Muted()} }},
		row(
			field(locales.ColActor(cx), "op:ada", "audit-actor", actor),
			field(locales.ColAction(cx), "accounts.suspend", "audit-action", action),
			field(locales.From(cx), "2026-11-30T00:00:00Z", "audit-from", from),
			field(locales.To(cx), "2026-12-01T00:00:00Z", "audit-to", to),
			ui.Button{Text: locales.Search(cx), TestID: "audit-search", OnPress: func() { records.Set(nil); load("") }},
		),
		core.Dynamic(func(cx *core.Scope) core.Node {
			recs := records.Get()
			if recs == nil {
				return muted(cx, locales.Loading(cx))
			}
			if len(*recs) == 0 {
				return muted(cx, locales.NoRecords(cx))
			}
			nodes := []core.Node{header(cx, locales.ColTime(cx), locales.ColActor(cx), locales.ColAction(cx), locales.ColSubject(cx), locales.ColDetails(cx))}
			for _, r := range *recs {
				nodes = append(nodes, cells(cx, []string{shortTime(r.Time), r.Actor, r.Action, r.Subject, details(r.Data)}))
			}
			return section(cx, locales.RecordsSection(cx), nodes...)
		}),
		core.Show{When: func() bool { return next.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			return row(small(locales.More(cx), "audit-more", ui.ButtonOutline, func() { load(next.GetUntracked()) }))
		}},
	}}
}

// details writes an audit record's data as key=value pairs in key order.
func details(data map[string]any) string {
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%v", k, data[k]))
	}
	return strings.Join(parts, " ")
}

// operatorsService returns the service the operators page reads, the console's own when the operator may read its operators file.
func (a *app) operatorsService() string {
	if a.home != "" && a.can(a.home, "operators.read") {
		return a.home
	}
	for _, name := range serviceOrder {
		if a.can(name, "operators.read") {
			return name
		}
	}
	return ""
}

// operatorsPage lists the operators and roles of the operators file in force, read-only: operators.yaml stays the source of truth.
func (a *app) operatorsPage(cx *core.Scope) core.Node {
	name := a.operatorsService()
	if name == "" {
		return core.Group{}
	}
	page := core.NewSignal[*operatorsPage](cx, nil)
	get(a, name, "/admin/v1/operators", nil, page)
	return core.View{Style: core.Style{Gap: 16}, Children: []core.Node{
		pageTitle(locales.NavOperators(cx)),
		muted(cx, locales.OperatorsNote(cx)),
		core.Dynamic(func(cx *core.Scope) core.Node {
			p := page.Get()
			if p == nil {
				return muted(cx, locales.Loading(cx))
			}
			// How each operator signs in is listed only to an operator with operators.read.auth; without it the columns are left out.
			auth := len(p.Operators) > 0 && p.Operators[0].Password != nil
			cols := []string{locales.Operator(cx), locales.ColRole(cx)}
			if auth {
				cols = append(cols, locales.Password(cx), locales.ColTotp(cx))
			}
			ops := []core.Node{header(cx, cols...)}
			for _, op := range p.Operators {
				texts := []string{op.ID, op.Role}
				if auth {
					texts = append(texts, yesNo(cx, op.Password != nil && *op.Password), yesNo(cx, op.TOTP != nil && *op.TOTP))
				}
				ops = append(ops, cells(cx, texts))
			}
			names := make([]string, 0, len(p.Roles))
			for r := range p.Roles {
				names = append(names, r)
			}
			slices.Sort(names)
			roles := []core.Node{header(cx, locales.ColRole(cx), locales.ColPermissions(cx))}
			for _, r := range names {
				roles = append(roles, cells(cx, []string{r, strings.Join(p.Roles[r], ", ")}))
			}
			return core.View{Style: core.Style{Gap: 16}, Children: []core.Node{
				section(cx, locales.OperatorsSection(cx), ops...),
				section(cx, locales.RolesSection(cx), roles...),
			}}
		}),
	}}
}
