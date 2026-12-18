package refs_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestScanAndPlanRenameTextKeyWithDataTables(t *testing.T) {
	type itemRow struct {
		ID    string   `table:"id,key"`
		Name  string   `table:"name,textkey"`
		Desc  string   `table:"desc,textkey"`
		Tags  []string `table:"tags,textkey"`
		Notes string   `table:"notes"`
	}
	type shopOfferRow struct {
		ID     string   `table:"id,key"`
		Label  string   `table:"label,textkey"`
		Badges []string `table:"badges,textkey"`
	}

	reg := datatable.NewRegistry()
	if err := datatable.RegisterRowType[itemRow](reg, "data/items.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := datatable.RegisterRowType[shopOfferRow](reg, "data/shop.yaml"); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	files := map[string]string{
		"game.yaml": "version: 2\nname: Shop\nid: dev.nsgo.shop\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n",
		"screens/hud.screen.yaml": `version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: item_label
    type: label
    textKey: item.potion.small
`,
		"locales/en.yaml": `# English strings
version: 1
locale: en
strings:
  item.potion.small: Small Potion
  item.potion.desc: Restores 25 HP.
`,
		"locales/ja.yaml": `version: 1
locale: ja
strings:
  item.potion.small: 小ポーション
  item.potion.desc: HPを25回復する。
`,
		"data/items.yaml": `# Item catalog
version: 1
rows:
  - id: potion
    name: item.potion.small # displayed in inventory
    desc: item.potion.desc
    tags: [item.potion.small, item.potion.desc]
    notes: item.potion.small
`,
		"data/shop.yaml": `version: 1
rows:
  - id: starter_pack
    label: "item.potion.small"
    badges:
      - item.potion.desc
      - item.potion.small
`,
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	proj, err := refs.ScanWith(os.DirFS(dir), refs.ScanOptions{DataTables: reg})
	if err != nil {
		t.Fatalf("ScanWith: %v", err)
	}
	usages := proj.TextKeyUsages("item.potion.small")
	// Expected: 2 in data/items.yaml (name + tags[0], NOT notes), 2 in data/shop.yaml (label + badges[1]),
	// 1 in locales/en.yaml, 1 in locales/ja.yaml, 1 in screens/hud.screen.yaml = 7 total.
	if len(usages) != 7 {
		t.Fatalf("TextKeyUsages = %d (%+v), want 7", len(usages), usages)
	}

	plan, err := refs.PlanRenameTextKeyWith(os.DirFS(dir), "item.potion.small", "item.potion.minor", refs.ScanOptions{DataTables: reg})
	if err != nil {
		t.Fatalf("PlanRenameTextKeyWith: %v", err)
	}
	if len(plan.UpdatedTextKeys) != 7 {
		t.Fatalf("UpdatedTextKeys = %d (%+v), want 7", len(plan.UpdatedTextKeys), plan.UpdatedTextKeys)
	}
	if len(plan.Writes) != 5 {
		t.Fatalf("Writes = %d, want 5 (2 tables, 2 locales, 1 screen)", len(plan.Writes))
	}
	if err := plan.Apply(dir); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	// Verify data/items.yaml: name and tags[0] updated, comment preserved, non-textkey notes untouched!
	itemsAfter, err := os.ReadFile(filepath.Join(dir, "data", "items.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	wantItems := `# Item catalog
version: 1
rows:
  - id: potion
    name: item.potion.minor # displayed in inventory
    desc: item.potion.desc
    tags: [item.potion.minor, item.potion.desc]
    notes: item.potion.small
`
	if string(itemsAfter) != wantItems {
		t.Fatalf("data/items.yaml after rename:\n%s\nwant:\n%s", itemsAfter, wantItems)
	}

	// Verify data/shop.yaml: double-quoted scalar preserves quoting, block list element rewritten.
	shopAfter, err := os.ReadFile(filepath.Join(dir, "data", "shop.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	wantShop := `version: 1
rows:
  - id: starter_pack
    label: "item.potion.minor"
    badges:
      - item.potion.desc
      - item.potion.minor
`
	if string(shopAfter) != wantShop {
		t.Fatalf("data/shop.yaml after rename:\n%s\nwant:\n%s", shopAfter, wantShop)
	}

	// Verify screen and locales were rewritten in the same plan.
	screenAfter, _ := os.ReadFile(filepath.Join(dir, "screens", "hud.screen.yaml"))
	if !strings.Contains(string(screenAfter), "textKey: item.potion.minor") {
		t.Fatalf("screen not rewritten:\n%s", screenAfter)
	}
	enAfter, _ := os.ReadFile(filepath.Join(dir, "locales", "en.yaml"))
	if !strings.Contains(string(enAfter), "item.potion.minor: Small Potion") {
		t.Fatalf("en.yaml not rewritten:\n%s", enAfter)
	}
	jaAfter, _ := os.ReadFile(filepath.Join(dir, "locales", "ja.yaml"))
	if !strings.Contains(string(jaAfter), "item.potion.minor: 小ポーション") {
		t.Fatalf("ja.yaml not rewritten:\n%s", jaAfter)
	}

	// Verify collision and unknown key errors with DataTables supplied.
	if _, err := refs.PlanRenameTextKeyWith(os.DirFS(dir), "item.potion.minor", "item.potion.desc", refs.ScanOptions{DataTables: reg}); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("collision error = %v, want already exists", err)
	}
	if _, err := refs.PlanRenameTextKeyWith(fstest.MapFS{}, "no.such.key", "new.key", refs.ScanOptions{DataTables: reg}); err == nil || !strings.Contains(err.Error(), "data tables") {
		t.Fatalf("missing key error = %v, want mention of data tables", err)
	}
}

func TestScanStructuredDataTableRefsAndTextKeys(t *testing.T) {
	type rewardRow struct {
		Icon  string `table:"icon"`
		Label string `table:"label,textkey"`
		Count int    `table:"count"`
	}
	type questRow struct {
		ID      string               `table:"id,key"`
		Rewards []rewardRow          `table:"rewards"`
		ByTier  map[string]rewardRow `table:"by_tier"`
	}

	reg := datatable.NewRegistry()
	if err := datatable.RegisterRowType[questRow](reg, "data/quests.yaml"); err != nil {
		t.Fatal(err)
	}

	fsys := fstest.MapFS{
		"game.yaml":       {Data: []byte("version: 2\nname: Quests\nid: dev.nsgo.quests\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n")},
		"icons/gold.png":  {Data: []byte("png")},
		"icons/crown.png": {Data: []byte("png")},
		"locales/en.yaml": {Data: []byte("version: 1\nlocale: en\nstrings:\n  reward.gold: Gold\n  reward.crown: Crown\n")},
		"data/quests.yaml": {Data: []byte(`version: 1
rows:
  - id: wolves
    rewards:
      - {icon: icons/gold.png, label: reward.gold, count: 50}
    by_tier:
      hard: {icon: icons/crown.png, label: reward.crown, count: 1}
`)},
	}

	proj, err := refs.ScanWith(fsys, refs.ScanOptions{DataTables: reg})
	if err != nil {
		t.Fatalf("ScanWith: %v", err)
	}
	// Asset paths inside nested list-of-structs and map-of-structs must be found.
	if got := proj.UsedBy("icons/gold.png"); len(got) != 1 || got[0].File != "data/quests.yaml" {
		t.Fatalf("UsedBy(icons/gold.png) = %+v, want 1 in data/quests.yaml", got)
	}
	if got := proj.UsedBy("icons/crown.png"); len(got) != 1 || got[0].File != "data/quests.yaml" {
		t.Fatalf("UsedBy(icons/crown.png) = %+v, want 1 in data/quests.yaml", got)
	}
	// Nested textkeys must be found and renameable.
	if got := proj.TextKeyUsages("reward.gold"); len(got) != 2 {
		t.Fatalf("TextKeyUsages(reward.gold) = %+v, want 2 (table + locale)", got)
	}
	if got := proj.TextKeyUsages("reward.crown"); len(got) != 2 {
		t.Fatalf("TextKeyUsages(reward.crown) = %+v, want 2 (table + locale)", got)
	}
	plan, err := refs.PlanRenameTextKeyWith(fsys, "reward.gold", "reward.coins", refs.ScanOptions{DataTables: reg})
	if err != nil {
		t.Fatalf("PlanRenameTextKeyWith: %v", err)
	}
	if len(plan.UpdatedTextKeys) != 2 {
		t.Fatalf("UpdatedTextKeys = %d, want 2", len(plan.UpdatedTextKeys))
	}

	// Non-integer version ("1") must not trigger recursive canonical datatable scanning.
	nonCanonFS := fstest.MapFS{
		"game.yaml":       {Data: []byte("version: 2\nname: Quests\nid: dev.nsgo.quests\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n")},
		"icons/gold.png":  {Data: []byte("png")},
		"data/other.yaml": {Data: []byte("version: \"1\"\nrows:\n  - meta:\n      icon: icons/gold.png\n")},
	}
	nonCanonProj, err := refs.ScanWith(nonCanonFS, refs.ScanOptions{})
	if err != nil {
		t.Fatalf("ScanWith non-canonical: %v", err)
	}
	if got := nonCanonProj.UsedBy("icons/gold.png"); len(got) != 0 {
		t.Fatalf("non-integer version YAML scanned nested mapping unexpectedly: %+v", got)
	}

	// Billion-laughs alias DAG in a canonical data table must terminate quickly.
	bombFS := fstest.MapFS{
		"game.yaml":      {Data: []byte("version: 2\nname: Quests\nid: dev.nsgo.quests\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n")},
		"icons/gold.png": {Data: []byte("png")},
		"data/bomb.yaml": {Data: []byte(`version: 1
rows:
  - id: x
    a0: &a0 {k1: icons/gold.png, k2: icons/gold.png, k3: icons/gold.png, k4: icons/gold.png}
    a1: &a1 {k1: *a0, k2: *a0, k3: *a0, k4: *a0}
    a2: &a2 {k1: *a1, k2: *a1, k3: *a1, k4: *a1}
    a3: &a3 {k1: *a2, k2: *a2, k3: *a2, k4: *a2}
    a4: &a4 {k1: *a3, k2: *a3, k3: *a3, k4: *a3}
    a5: &a5 {k1: *a4, k2: *a4, k3: *a4, k4: *a4}
    a6: &a6 {k1: *a5, k2: *a5, k3: *a5, k4: *a5}
    a7: &a7 {k1: *a6, k2: *a6, k3: *a6, k4: *a6}
    a8: &a8 {k1: *a7, k2: *a7, k3: *a7, k4: *a7}
    a9: &a9 {k1: *a8, k2: *a8, k3: *a8, k4: *a8}
    a10: &a10 {k1: *a9, k2: *a9, k3: *a9, k4: *a9}
`)},
	}
	if _, err := refs.ScanWith(bombFS, refs.ScanOptions{}); err != nil {
		t.Fatalf("ScanWith(bomb): %v", err)
	}
}
