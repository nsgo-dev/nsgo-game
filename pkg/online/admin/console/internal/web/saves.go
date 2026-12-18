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

const savesPath = "/admin/v1/cloudsave"

// savesPage browses an account's cloud save slots and their kept versions, downloads a version and restores one.
func (a *app) savesPage(cx *core.Scope) core.Node {
	input := core.NewSignal(cx, a.saveAccount.GetUntracked())
	open := func() { a.saveAccount.Set(trimmed(input.GetUntracked())) }
	stats := core.NewSignal[*saveStats](cx, nil)
	get(a, svcCloudsave, savesPath+"/stats", nil, stats)
	return core.View{Style: core.Style{Gap: 16}, Children: []core.Node{
		pageTitle(locales.NavSaves(cx)),
		core.Dynamic(func(cx *core.Scope) core.Node {
			s := stats.Get()
			if s == nil {
				return core.Group{}
			}
			return muted(cx, locales.SaveStats(cx, int(s.Accounts), int(s.Slots), bytesText(s.Bytes)))
		}),
		row(
			field(locales.ColAccount(cx), locales.AccountPlaceholder(cx), "save-account", input),
			ui.Button{Text: locales.Open(cx), OnPress: open, TestID: "save-open"},
		),
		core.Dynamic(func(cx *core.Scope) core.Node {
			id := a.saveAccount.Get()
			if id == "" {
				return core.Group{}
			}
			return a.accountSlots(cx, id)
		}),
	}}
}

func (a *app) accountSlots(cx *core.Scope, id string) core.Node {
	slots := core.NewSignal[*struct {
		Slots []saveVersion `json:"slots"`
	}](cx, nil)
	selected := core.NewSignal(cx, "")
	base := savesPath + "/accounts/" + url.PathEscape(id)
	reloadSlots := func() { get(a, svcCloudsave, base+"/slots", nil, slots) }
	reloadSlots()
	return core.View{Style: core.Style{Gap: 16}, Children: []core.Node{
		core.Dynamic(func(cx *core.Scope) core.Node {
			s := slots.Get()
			if s == nil {
				return muted(cx, locales.Loading(cx))
			}
			if len(s.Slots) == 0 {
				return section(cx, locales.SlotsSection(cx, id), muted(cx, locales.NoSlots(cx)))
			}
			nodes := []core.Node{header(cx, locales.ColSlot(cx), locales.ColVersion(cx), locales.ColSize(cx), locales.ColCreated(cx), "")}
			for _, v := range s.Slots {
				v := v
				nodes = append(nodes, cells(cx, []string{v.Slot, versionText(cx, v), bytesText(v.Size), shortTime(v.Created)},
					small(locales.Versions(cx), "slot-"+v.Slot, ui.ButtonOutline, func() { selected.Set(v.Slot) })))
			}
			return section(cx, locales.SlotsSection(cx, id), nodes...)
		}),
		core.Dynamic(func(cx *core.Scope) core.Node {
			slot := selected.Get()
			if slot == "" {
				return core.Group{}
			}
			return a.slotVersions(cx, id, slot, base+"/slots/"+url.PathEscape(slot), reloadSlots)
		}),
	}}
}

// versionText says a slot version's number, and that it is a deletion.
func versionText(cx *core.Scope, v saveVersion) string {
	if v.Deleted {
		return locales.VersionDeleted(cx, strconv.FormatInt(v.Version, 10))
	}
	return strconv.FormatInt(v.Version, 10)
}

func (a *app) slotVersions(cx *core.Scope, id, slot, path string, reloadSlots func()) core.Node {
	versions := core.NewSignal[*struct {
		Versions []saveVersion `json:"versions"`
	}](cx, nil)
	reload := func() { get(a, svcCloudsave, path+"/versions", nil, versions) }
	reload()
	return core.Dynamic(func(cx *core.Scope) core.Node {
		vs := versions.Get()
		if vs == nil {
			return muted(cx, locales.Loading(cx))
		}
		nodes := []core.Node{header(cx, locales.ColVersion(cx), locales.ColSize(cx), locales.ColCreated(cx), locales.ColHash(cx), "")}
		for i, v := range vs.Versions {
			v := v
			n := strconv.FormatInt(v.Version, 10)
			var actions []core.Node
			if a.can(svcCloudsave, "cloudsave.read.payload") && !v.Deleted {
				actions = append(actions, small(locales.Download(cx), "download-"+n, ui.ButtonOutline, func() { a.downloadVersion(id, slot, path, v.Version) }))
			}
			if a.can(svcCloudsave, "cloudsave.restore") && i > 0 && !v.Deleted {
				actions = append(actions, small(locales.Restore(cx), "restore-"+n, ui.ButtonDanger, func() {
					a.ask(&confirmation{title: locales.Restore(cx), description: locales.RestoreDetail(cx, n, slot, id), action: locales.Restore(cx), run: func(reason, _ string) {
						var written saveVersion
						a.run(svcCloudsave, request{method: http.MethodPost, path: path + "/restore", reason: reason, body: map[string]int64{"version": v.Version}}, &written, func(err error) {
							if err != nil {
								a.fail(err)
								return
							}
							a.notice.Set(locales.Restored(cx, n, slot, strconv.FormatInt(written.Version, 10)))
							reload()
							reloadSlots()
						})
					}})
				}))
			}
			hash := strings.TrimPrefix(v.Hash, "sha256:")
			if len(hash) > 12 {
				hash = hash[:12]
			}
			nodes = append(nodes, cells(cx, []string{versionText(cx, v), bytesText(v.Size), shortTime(v.Created), hash}, actions...))
		}
		return section(cx, locales.VersionsSection(cx, slot), nodes...)
	})
}

// downloadVersion saves a kept version's payload as a file.
func (a *app) downloadVersion(id, slot, path string, version int64) {
	var data []byte
	n := strconv.FormatInt(version, 10)
	a.run(svcCloudsave, request{method: http.MethodGet, path: path + "/versions/" + n}, &data, func(err error) {
		if err != nil {
			a.fail(err)
			return
		}
		a.cx.SaveFile(core.SaveOptions{Name: id + "-" + slot + "-" + n + ".bin", MIME: "application/octet-stream", Data: data}, func(bool, string, error) {})
	})
}
