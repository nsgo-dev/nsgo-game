package repocheck_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// schemaDocs maps each format's entry on docs/public/en/formats.md that has a published JSON Schema to the schema URL, or URLs when one format reads several versions. The test checks each file in docs/public/schemas and its $id, and TestFormatsPage already checks that the entry exists on both pages, so a schema entry added here names a schema the Check workflow also verifies against the Go types.
var schemaDocs = map[string][]string{
	"assets#groups":               {"https://nsgo.games/schemas/assets-groups.v1.json"},
	"project":                     {"https://nsgo.games/schemas/game.v1.json", "https://nsgo.games/schemas/game.v2.json"},
	"project#brief":               {"https://nsgo.games/schemas/brief.v1.json"},
	"project#assets-plan":         {"https://nsgo.games/schemas/assets-plan.v1.json"},
	"tooling/templatemeta":        {"https://nsgo.games/schemas/template.v1.json"},
	"battle#rules":                {"https://nsgo.games/schemas/battle-rules.v1.json"},
	"battle#states":               {"https://nsgo.games/schemas/battle-states.v1.json"},
	"editor#settings":             {"https://nsgo.games/schemas/editor-settings.v1.json"},
	"editor#permissions":          {"https://nsgo.games/schemas/permissions.v1.json"},
	"editor#automations":          {"https://nsgo.games/schemas/automations.v1.json"},
	"editor#agent-thread":         {"https://nsgo.games/schemas/agent-thread.v1.json"},
	"editor#checkpoint":           {"https://nsgo.games/schemas/checkpoint.v1.json"},
	"editor#usage":                {"https://nsgo.games/schemas/usage.v1.json"},
	"importsettings":              {"https://nsgo.games/schemas/import.v1.json"},
	"importsettings#source":       {"https://nsgo.games/schemas/source.v1.json"},
	"l10n#strings":                {"https://nsgo.games/schemas/l10n.v1.json"},
	"launcher#plugin":             {"https://nsgo.games/schemas/launcher-plugin.v1.json"},
	"modding":                     {"https://nsgo.games/schemas/mod.v1.json", "https://nsgo.games/schemas/mod.v2.json"},
	"modding#workshop":            {"https://nsgo.games/schemas/workshop.v1.json"},
	"modding#modkit":              {"https://nsgo.games/schemas/modkit.v1.json"},
	"modding/modtest":             {"https://nsgo.games/schemas/modtest.v1.json"},
	"gameplugin/manifest":         {"https://nsgo.games/schemas/plugin.v1.json"},
	"tooling/hotreload":           {"https://nsgo.games/schemas/material.v1.json"},
	"voxel":                       {"https://nsgo.games/schemas/voxel.v1.json"},
	"world3d#gridmap":             {"https://nsgo.games/schemas/gridmap.v1.json"},
	"world3d#terrain":             {"https://nsgo.games/schemas/terrain.v1.json"},
	"world3d#foliage":             {"https://nsgo.games/schemas/foliage.v1.json"},
	"sceneformat":                 {"https://nsgo.games/schemas/scene.v1.json", "https://nsgo.games/schemas/scene.v2.json", "https://nsgo.games/schemas/scene.v3.json", "https://nsgo.games/schemas/scene.v4.json"},
	"spawn":                       {"https://nsgo.games/schemas/spawn.v1.json"},
	"gameui/gamewidget":           {"https://nsgo.games/schemas/screen.v1.json"},
	"gameui/gamewidget#credits":   {"https://nsgo.games/schemas/credits.v1.json"},
	"input#touch":                 {"https://nsgo.games/schemas/touchlayout.v1.json"},
	"input#rumble":                {"https://nsgo.games/schemas/rumble.v1.json"},
	"pathfind3d/navbake3d":        {"https://nsgo.games/schemas/navmesh.v1.json"},
	"render3d#lightprobes":        {"https://nsgo.games/schemas/lightprobes.v1.json"},
	"render3d#lightmaps":          {"https://nsgo.games/schemas/lightmaps.v1.json"},
	"render3d#shadergraph":        {"https://nsgo.games/schemas/shadergraph.v1.json"},
	"render3d#pipelines":          {"https://nsgo.games/schemas/pipelines.v1.json"},
	"tilemap#tileset":             {"https://nsgo.games/schemas/tileset.v1.json"},
	"tilemap#pattern":             {"https://nsgo.games/schemas/tilepattern.v1.json"},
	"resource":                    {"https://nsgo.games/schemas/resource.v1.json"},
	"animclip":                    {"https://nsgo.games/schemas/states.v1.json"},
	"particles":                   {"https://nsgo.games/schemas/particles.v1.json"},
	"particles#3d":                {"https://nsgo.games/schemas/particles3d.v1.json"},
	"skeletal":                    {"https://nsgo.games/schemas/skeletal.v1.json"},
	"cutscene":                    {"https://nsgo.games/schemas/cutscene.v1.json", "https://nsgo.games/schemas/cutscene.v2.json"},
	"datatable":                   {"https://nsgo.games/schemas/datatable.v1.json"},
	"stats":                       {"https://nsgo.games/schemas/stats.v1.json", "https://nsgo.games/schemas/stats.v2.json"},
	"inventory":                   {"https://nsgo.games/schemas/inventory.v1.json", "https://nsgo.games/schemas/inventory.v2.json"},
	"inventory#recipes":           {"https://nsgo.games/schemas/recipes.v1.json"},
	"quest":                       {"https://nsgo.games/schemas/quest.v1.json", "https://nsgo.games/schemas/quest.v2.json"},
	"loot":                        {"https://nsgo.games/schemas/loot.v1.json"},
	"placement":                   {"https://nsgo.games/schemas/placement.v1.json"},
	"match3":                      {"https://nsgo.games/schemas/match3.v1.json"},
	"cards/deck":                  {"https://nsgo.games/schemas/cardset.v1.json"},
	"rhythm":                      {"https://nsgo.games/schemas/beatmap.v1.json"},
	"rhythm#chart":                {"https://nsgo.games/schemas/chart.v1.json"},
	"rts#map":                     {"https://nsgo.games/schemas/rts-map.v1.json"},
	"vehicle3d#track":             {"https://nsgo.games/schemas/vehicle3d-track.v1.json"},
	"tooling/playtest":            {"https://nsgo.games/schemas/playtest.v1.json"},
	"online/liveops#ads":          {"https://nsgo.games/schemas/ads.v1.json"},
	"online/liveops#reminders":    {"https://nsgo.games/schemas/reminders.v1.json"},
	"online/liveops/inbox":        {"https://nsgo.games/schemas/liveops-news.v1.json"},
	"online/liveops/inbox#codes":  {"https://nsgo.games/schemas/liveops-codes.v1.json"},
	"online/liveops/remoteconfig": {"https://nsgo.games/schemas/remoteconfig.v1.json"},
	"online/netplay/wire":         {"https://nsgo.games/schemas/wire.v1.json"},
	"online/netplay/roomstate":    {"https://nsgo.games/schemas/roomstate.v1.json"},
	"online/netplay#replication":  {"https://nsgo.games/schemas/replication.v1.json"},
	"online/social":               {"https://nsgo.games/schemas/social.v1.json"},
	"flow#vars":                   {"https://nsgo.games/schemas/vars.v1.json"},
	"flow#mapevent":               {"https://nsgo.games/schemas/mapevent.v1.json"},
	"gametime":                    {"https://nsgo.games/schemas/calendar.v1.json"},
	"gametime#schedules":          {"https://nsgo.games/schemas/schedules.v1.json"},
	"gametime#daynight":           {"https://nsgo.games/schemas/daynight.v1.json"},
	"tooling/library":             {"https://nsgo.games/schemas/pack.v1.json"},
	"tooling/library#index":       {"https://nsgo.games/schemas/library.v1.json", "https://nsgo.games/schemas/library.v2.json"},
	"ai#bt":                       {"https://nsgo.games/schemas/bt.v1.json"},
	"ai#statetree":                {"https://nsgo.games/schemas/statetree.v1.json"},
	"mergegame":                   {"https://nsgo.games/schemas/mergechains.v1.json"},
	"mergegame#generators":        {"https://nsgo.games/schemas/mergegenerators.v1.json"},
	"mergegame#orders":            {"https://nsgo.games/schemas/mergeorders.v1.json"},
	"farming":                     {"https://nsgo.games/schemas/crops.v1.json"},
}

// programWrittenDocs maps each formattest format whose files a program writes for itself to what writes it. Such a file has no schema because no person edits it, so there is nothing for an editor to complete or validate.
var programWrittenDocs = map[string]string{
	"editor/agentdir":                   programWrittenFile,
	"editor#layout":                     programWrittenFile,
	"editor#recent":                     programWrittenFile,
	"editor#thread":                     programWrittenFile,
	"launcher":                          programWrittenFile,
	"launcher#library-install":          programWrittenFile,
	"online/achievements#progress":      programWrittenFile,
	"online/admin":                      programWrittenFile,
	"online/admin/console":              programWrittenFile,
	"online/admin#totp":                 programWrittenFile,
	"online/cloudsave":                  programWrittenFile,
	"online/gameserver":                 programWrittenFile,
	"placement#layout":                  programWrittenFile,
	"online/gameserver/loadtest":        programWrittenFile,
	"online/gameserver/loadtest#report": programWrittenFile,
	"online/leaderboard":                programWrittenFile,
	"online/leaderboard/selfhost":       programWrittenFile,
	"online/leaderboard/selfhost#admin": programWrittenFile,
	"online/liveops/analytics":          programWrittenFile,
	"online/liveops/schedule":           programWrittenFile,
	"replay":                            programWrittenFile,
	"rhythm#calibrations":               programWrittenFile,
	"statedump":                         programWrittenFile,
	"tooling/assetbuild":                programWrittenFile,
	"tooling/bench":                     programWrittenFile,
	"tooling/gamedebug#movie":           programWrittenFile,
	"tooling/genjob":                    programWrittenFile,
	"tooling/library#trust":             programWrittenFile,
	"tooling/playtest#report":           programWrittenFile,
	"tooling/storecapture":              programWrittenFile,
	"undo":                              programWrittenFile,
	"assets/remotefile#cache":           programWrittenFile,
	"mergegame#board":                   programWrittenFile,
}

// authoredSchemaDebt is the explicit allowlist of authored formats that still have no published schema. Every entry predates this guard, and the list only shrinks: a format is removed when its schema is published, and a new authored format must publish its schema in the same change that adds it, so it is never added here. An entry is a checked-in name, not a free-form reason a change can write for itself.
var authoredSchemaDebt = []string{
	"ability",
	"ai",
	"ai#goap",
	"anim3d#bonemap",
	"assets/remotefile#manifest",
	"bullets",
	"cards",
	"cues",
	"editor",
	"editor#agents",
	"editor/diaglog",
	"fighting",
	"framedata",
	"idle",
	"input#glyphs",
	"l10n",
	"loot#pool",
	"online/accounts",
	"online/accounts/authtoken",
	"online/achievements",
	"online/antiaddiction",
	"online/economy",
	"online/liveops/analytics#config",
	"online/netplay#layout",
	"particles#effect",
	"pathfind/navbake",
	"platformer",
	"procgen",
	"procgen#placement",
	"procgen#rooms",
	"progression",
	"progression#pack",
	"quality",
	"rooms",
	"rpgdata",
	"rts",
	"sceneformat#conflict",
	"tags",
	"tilemap#chunk",
	"tooling/dlc",
	"tooling/refs",
	"vehicle3d",
	"vehicle3d#ghost",
	"vn",
	"worldmap",
}

// programWrittenFile is the reason of a format whose files a program writes for itself, such as a save, a cache or a report.
const programWrittenFile = "the file is written by a program for itself, not by a person"

// TestEveryFormattestFormatHasASchemaOrAReason fails when a formattest format is in none of schemaDocs, programWrittenDocs and authoredSchemaDebt, so a new format that lands without a published schema fails CI, and when a schema URL is missing from docs/public/schemas or names another $id.
func TestEveryFormattestFormatHasASchemaOrAReason(t *testing.T) {
	docs := conformanceDocs(t)
	if len(docs) == 0 {
		t.Fatal("found no formattest.Format literal; the scan is broken")
	}
	seen := map[string]bool{}
	for _, list := range docs {
		for _, doc := range list {
			if doc != "" {
				seen[doc] = true
			}
		}
	}
	for doc, urls := range schemaDocs {
		if !seen[doc] {
			t.Errorf("schemaDocs lists %s, which no formattest.Format names as its Doc; remove it or fix the Doc", doc)
		}
		for _, url := range urls {
			checkPublishedSchema(t, url)
		}
	}
	for doc, why := range programWrittenDocs {
		if why == "" {
			t.Errorf("programWrittenDocs gives no reason for %s", doc)
		}
		if !seen[doc] {
			t.Errorf("programWrittenDocs lists %s, which no formattest.Format names as its Doc; remove it", doc)
		}
		if _, ok := schemaDocs[doc]; ok {
			t.Errorf("%s has a published schema and is listed as program-written; keep it in one place", doc)
		}
	}
	debt := map[string]bool{}
	for _, doc := range authoredSchemaDebt {
		if debt[doc] {
			t.Errorf("authoredSchemaDebt lists %s twice", doc)
		}
		debt[doc] = true
		if _, ok := schemaDocs[doc]; ok {
			t.Errorf("%s has a published schema and is on the schema debt list; remove it from authoredSchemaDebt", doc)
		}
		if _, ok := programWrittenDocs[doc]; ok {
			t.Errorf("%s is listed as both authored and program-written; keep it in one list", doc)
		}
		if !seen[doc] {
			t.Errorf("authoredSchemaDebt lists %s, which no formattest.Format names as its Doc; remove it", doc)
		}
	}
	for doc := range seen {
		if _, ok := schemaDocs[doc]; ok {
			continue
		}
		if _, ok := programWrittenDocs[doc]; ok {
			continue
		}
		if debt[doc] {
			continue
		}
		t.Errorf("formattest format %s has no published schema and is in neither programWrittenDocs nor authoredSchemaDebt; a new authored format must publish its schema in the change that adds it, and authoredSchemaDebt only shrinks", doc)
	}
}

// checkPublishedSchema checks that url names a schema file under docs/public/schemas and that the file's $id is url.
func checkPublishedSchema(t *testing.T, url string) {
	t.Helper()
	name := filepath.Base(url)
	path := filepath.Join("docs", "public", "schemas", name)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("schemaDocs names %s, but %s: %v", url, path, err)
		return
	}
	var doc struct {
		ID string `json:"$id"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Errorf("%s: %v", path, err)
		return
	}
	if doc.ID != url {
		t.Errorf("%s has $id %q, want %q", path, doc.ID, url)
	}
}
