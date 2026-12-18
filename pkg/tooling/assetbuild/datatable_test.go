package assetbuild_test

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetbuild"
)

type dropTableRow struct {
	ID             string  `table:"id,key" schema:"required"`
	Item           string  `table:"item" schema:"required"`
	Weight         float64 `table:"weight,server" schema:"required,minimum=0"`
	AntiCheatLimit int     `table:"anti_cheat_limit,server"`
	Note           string  `table:"note,client"`
}

type itemTableRow struct {
	ID         string `table:"id,key" schema:"required"`
	Name       string `table:"name" schema:"required"`
	ServerSeed string `table:"server_seed,server"`
}

func makeDataTableRegistry(t *testing.T) *datatable.Registry {
	t.Helper()
	reg := datatable.NewRegistry()
	if err := datatable.RegisterRowType[dropTableRow](reg, "data/drops.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := datatable.RegisterRowType[itemTableRow](reg, "data/nested/items.yml"); err != nil {
		t.Fatal(err)
	}
	return reg
}

func TestDataTableBuildTargetStripsServerColumnsAndChecksCache(t *testing.T) {
	root := t.TempDir()
	writeProjectFile(t, root, "data/drops.yaml", `# Secret drop table
version: 1
rows:
  - note: Rare sword
    weight: 0.05
    anti_cheat_limit: 3
    item: sword
    id: d1
  - id: d2
    item: potion
    weight: 0.95
    anti_cheat_limit: 99
    note: Healing item
`)
	writeProjectFile(t, root, "data/nested/items.yml", `version: 1
rows:
  - id: sword
    name: Iron Sword
    server_seed: hidden_seed_42
  - id: potion
    name: Small Potion
    server_seed: hidden_seed_99
`)
	// A non-YAML file in data/ is ignored; dotfile is ignored.
	writeProjectFile(t, root, "data/README.md", "Canonical tables.\n")
	writeProjectFile(t, root, "data/.hidden.yaml", "version: 1\nrows: []\n")

	cfg := &project.Assets{
		DataTables: []project.DataTableTarget{
			{In: "data", Out: "build/client/data", Side: "client"},
			{In: "data", Out: "build/server/data", Side: "server"},
		},
	}

	reg := makeDataTableRegistry(t)
	b := &assetbuild.Builder{
		Root:       root,
		DataTables: reg,
	}
	rep, err := b.Build(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if rep.Count(assetbuild.Built) != 2 {
		t.Fatalf("built = %d, want 2 (%+v)", rep.Count(assetbuild.Built), rep.Targets)
	}

	// Scan EVERY file under build/client/data for ANY server column name or value.
	serverColumns := []string{"weight", "anti_cheat_limit", "server_seed", "hidden_seed_42", "hidden_seed_99"}
	err = filepath.WalkDir(filepath.Join(root, "build", "client", "data"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		lower := strings.ToLower(string(raw))
		for _, name := range serverColumns {
			if strings.Contains(lower, name) {
				t.Errorf("client output %s leaked server column/value %q:\n%s", p, name, raw)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk client output: %v", err)
	}

	// Verify client drops.yaml loads cleanly with the full row type, deterministic bytes,
	// struct order, and zeroed server columns.
	clientDropsPath := filepath.Join(root, "build", "client", "data", "drops.yaml")
	clientDropsBytes, err := os.ReadFile(clientDropsPath)
	if err != nil {
		t.Fatalf("read client drops.yaml: %v", err)
	}
	const wantClientDrops = datatable.SchemaComment + "\n" + "version: 1\nrows:\n" +
		"  - id: d1\n    item: sword\n    note: Rare sword\n" +
		"  - id: d2\n    item: potion\n    note: Healing item\n"
	if string(clientDropsBytes) != wantClientDrops {
		t.Fatalf("client drops.yaml =\n%s\nwant:\n%s", clientDropsBytes, wantClientDrops)
	}
	loadedDrops, err := datatable.LoadYAML[dropTableRow]("drops.yaml", clientDropsBytes)
	if err != nil {
		t.Fatalf("LoadYAML[dropTableRow] on stripped client output: %v", err)
	}
	if len(loadedDrops) != 2 || loadedDrops[0].Weight != 0 || loadedDrops[0].AntiCheatLimit != 0 || loadedDrops[0].Note != "Rare sword" {
		t.Fatalf("unexpected loadedDrops: %+v", loadedDrops)
	}

	// Verify server drops.yaml stripped client-only column `note` and kept `weight` and `anti_cheat_limit`.
	serverDropsBytes, err := os.ReadFile(filepath.Join(root, "build", "server", "data", "drops.yaml"))
	if err != nil {
		t.Fatalf("read server drops.yaml: %v", err)
	}
	if strings.Contains(string(serverDropsBytes), "note") || !strings.Contains(string(serverDropsBytes), "weight") {
		t.Fatalf("unexpected server drops.yaml:\n%s", serverDropsBytes)
	}

	// Second build is up to date.
	rep2, err := b.Build(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Build 2: %v", err)
	}
	if rep2.Count(assetbuild.UpToDate) != 2 {
		t.Fatalf("Build 2 up to date = %d, want 2 (%+v)", rep2.Count(assetbuild.UpToDate), rep2.Targets)
	}

	// Check mode without cache verifies disk outputs match freshly stripped bytes.
	if err := os.Remove(filepath.Join(root, ".game", "assets-cache.yaml")); err != nil {
		t.Fatal(err)
	}
	checkBuilder := &assetbuild.Builder{Root: root, DataTables: reg, Check: true}
	repCheck, err := checkBuilder.Build(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Check build: %v", err)
	}
	if repCheck.Count(assetbuild.UpToDate) != 2 {
		t.Fatalf("Check build up to date = %d, want 2 (%+v)", repCheck.Count(assetbuild.UpToDate), repCheck.Targets)
	}

	// Dropping a stray YAML file into build/client/data is caught by Check and removed by Build.
	stray := filepath.Join(root, "build", "client", "data", "unfiltered.yaml")
	writeProjectFile(t, root, "build/client/data/unfiltered.yaml", "version: 1\nrows: []\n")
	repStale, err := checkBuilder.Build(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Check build with stray: %v", err)
	}
	if repStale.Count(assetbuild.Stale) != 1 {
		t.Fatalf("Check build with stray stale = %d, want 1 (%+v)", repStale.Count(assetbuild.Stale), repStale.Targets)
	}
	if _, err := b.Build(context.Background(), cfg); err != nil {
		t.Fatalf("Build cleanup stray: %v", err)
	}
	if _, err := os.Stat(stray); !os.IsNotExist(err) {
		t.Fatalf("stray file %s still exists after Build", stray)
	}

	// Changing a struct's side tag invalidates the cache even when YAML bytes do not change.
	type dropV2 struct {
		ID             string  `table:"id,key" schema:"required"`
		Item           string  `table:"item" schema:"required"`
		Weight         float64 `table:"weight,server" schema:"required,minimum=0"`
		AntiCheatLimit int     `table:"anti_cheat_limit,server"`
		Note           string  `table:"note,server"` // moved from client to server!
	}
	reg2 := datatable.NewRegistry()
	if err := datatable.RegisterRowType[dropV2](reg2, "data/drops.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := datatable.RegisterRowType[itemTableRow](reg2, "data/nested/items.yml"); err != nil {
		t.Fatal(err)
	}
	b2 := &assetbuild.Builder{Root: root, DataTables: reg2}
	repTagChange, err := b2.Build(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Build after side tag change: %v", err)
	}
	if repTagChange.Count(assetbuild.Built) != 2 {
		t.Fatalf("Build after side tag change built = %d, want 2 (%+v)", repTagChange.Count(assetbuild.Built), repTagChange.Targets)
	}
	updatedClient, err := os.ReadFile(clientDropsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(updatedClient), "note") {
		t.Fatalf("client drops.yaml still has note after moving it to server:\n%s", updatedClient)
	}

	// Deterministic bytes across clean builds in two separate directories.
	root2 := t.TempDir()
	writeProjectFile(t, root2, "data/drops.yaml", `# Different comment
version: 1
rows:
  - id: d1
    item: sword
    weight: 0.05
    anti_cheat_limit: 3
    note: Rare sword
  - id: d2
    item: potion
    weight: 0.95
    anti_cheat_limit: 99
    note: Healing item
`)
	writeProjectFile(t, root2, "data/nested/items.yml", `version: 1
rows:
  - id: sword
    name: Iron Sword
    server_seed: hidden_seed_42
  - id: potion
    name: Small Potion
    server_seed: hidden_seed_99
`)
	if _, err := (&assetbuild.Builder{Root: root2, DataTables: reg}).Build(context.Background(), cfg); err != nil {
		t.Fatalf("Build root2: %v", err)
	}
	clientDrops2, err := os.ReadFile(filepath.Join(root2, "build", "client", "data", "drops.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(clientDropsBytes, clientDrops2) {
		t.Fatalf("client builds not deterministic across roots:\n%s\n---\n%s", clientDropsBytes, clientDrops2)
	}
}

func TestDataTableBuildTargetRefusesUnregisteredTableAndMissingRegistry(t *testing.T) {
	root := t.TempDir()
	writeProjectFile(t, root, "data/drops.yaml", "version: 1\nrows:\n  - id: d1\n    item: sword\n    weight: 1\n")
	writeProjectFile(t, root, "data/secret_odds.yaml", "version: 1\nrows:\n  - id: o1\n    chance: 0.001\n")

	cfg := &project.Assets{
		DataTables: []project.DataTableTarget{
			{In: "data", Out: "build/client/data", Side: "client"},
		},
	}

	// Missing registry fails.
	if _, err := (&assetbuild.Builder{Root: root}).Build(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "no data table row types registered") {
		t.Fatalf("Build with nil DataTables error = %v, want missing registry error", err)
	}

	// Unregistered table under `in` fails and writes NOTHING to `out`.
	reg := datatable.NewRegistry()
	if err := datatable.RegisterRowType[dropTableRow](reg, "data/drops.yaml"); err != nil {
		t.Fatal(err)
	}
	_, err := (&assetbuild.Builder{Root: root, DataTables: reg}).Build(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "data/secret_odds.yaml") || !strings.Contains(err.Error(), "matches no registered data table row type") {
		t.Fatalf("Build with unregistered table error = %v, want unregistered table error", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "build", "client", "data")); !os.IsNotExist(statErr) {
		t.Fatalf("output directory should not have been created when an unregistered table is present")
	}
}

func TestDataTableBuildTargetRefusesInvalidCanonicalTable(t *testing.T) {
	root := t.TempDir()
	// First table is valid, second table is missing required server column `weight`.
	// Validation must fail before writing any output so no partial build is left behind.
	writeProjectFile(t, root, "data/a_items.yaml", "version: 1\nrows:\n  - id: sword\n    name: Sword\n    server_seed: seed1\n")
	writeProjectFile(t, root, "data/b_drops.yaml", "version: 1\nrows:\n  - id: d1\n    item: sword\n    note: Rare\n")

	reg := datatable.NewRegistry()
	if err := datatable.RegisterRowType[itemTableRow](reg, "data/a_items.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := datatable.RegisterRowType[dropTableRow](reg, "data/b_drops.yaml"); err != nil {
		t.Fatal(err)
	}
	cfg := &project.Assets{
		DataTables: []project.DataTableTarget{
			{In: "data", Out: "build/client/data", Side: "client"},
		},
	}
	_, err := (&assetbuild.Builder{Root: root, DataTables: reg}).Build(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "weight") {
		t.Fatalf("Build with missing required server column error = %v, want error mentioning weight", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "build", "client", "data")); !os.IsNotExist(statErr) {
		t.Fatalf("output directory should not have been created when a later table fails validation")
	}
}

func TestDataTableBuildTargetRefusesSymlinkEscape(t *testing.T) {
	outside := t.TempDir()
	outsideFile := filepath.Join(outside, "drops.yaml")
	if err := os.WriteFile(outsideFile, []byte("version: 1\nrows:\n  - id: d1\n    item: sword\n    weight: 0.5\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := datatable.NewRegistry()
	if err := datatable.RegisterRowType[dropTableRow](reg, "data/drops.yaml"); err != nil {
		t.Fatal(err)
	}
	cfg := &project.Assets{
		DataTables: []project.DataTableTarget{
			{In: "data", Out: "build/client/data", Side: "client"},
		},
	}

	// 1. Symlink inside `in` pointing outside root must be refused.
	rootIn := t.TempDir()
	if err := os.MkdirAll(filepath.Join(rootIn, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(rootIn, "data", "drops.yaml")); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	if _, err := (&assetbuild.Builder{Root: rootIn, DataTables: reg}).Build(context.Background(), cfg); err == nil {
		t.Fatal("Build succeeded with symlink input escaping project root, want error")
	}

	// 2. Symlink at `out` pointing outside root must be refused without writing to outside.
	rootOut := t.TempDir()
	writeProjectFile(t, rootOut, "data/drops.yaml", "version: 1\nrows:\n  - id: d1\n    item: sword\n    weight: 0.5\n    note: Rare\n")
	outsideOut := t.TempDir()
	if err := os.MkdirAll(filepath.Join(rootOut, "build", "client"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideOut, filepath.Join(rootOut, "build", "client", "data")); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	if _, err := (&assetbuild.Builder{Root: rootOut, DataTables: reg}).Build(context.Background(), cfg); err == nil {
		t.Fatal("Build succeeded with symlink output directory escaping project root, want error")
	}
	if entries, err := os.ReadDir(outsideOut); err != nil || len(entries) != 0 {
		t.Fatalf("outside output dir was modified: entries=%v err=%v", entries, err)
	}
}

func TestDataTableBuildTargetWithManifestAndResourcesDir(t *testing.T) {
	root := t.TempDir()
	writeProjectFile(t, root, "data/drops.yaml", "version: 1\nrows:\n  - id: d1\n    item: sword\n    weight: 0.5\n    note: Rare\n")

	reg := datatable.NewRegistry()
	if err := datatable.RegisterRowType[dropTableRow](reg, "data/drops.yaml"); err != nil {
		t.Fatal(err)
	}
	cfg := &project.Assets{
		DataTables: []project.DataTableTarget{
			{In: "data", Out: "assets/data", Side: "client"},
		},
		Manifest: &project.ManifestTarget{
			In:  "assets",
			Out: "gen/assets_gen.go",
		},
	}

	rep, err := (&assetbuild.Builder{Root: root, DataTables: reg, ResourcesDir: "resources"}).Build(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Build with ResourcesDir: %v", err)
	}
	if rep.Count(assetbuild.Built) != 2 {
		t.Fatalf("built = %d, want 2 (%+v)", rep.Count(assetbuild.Built), rep.Targets)
	}
	got, err := os.ReadFile(filepath.Join(root, "resources", "data", "drops.yaml"))
	if err != nil {
		t.Fatalf("read resources/data/drops.yaml: %v", err)
	}
	if strings.Contains(string(got), "weight") {
		t.Fatalf("resources/data/drops.yaml leaked weight:\n%s", got)
	}
	gen, err := os.ReadFile(filepath.Join(root, "gen", "assets_gen.go"))
	if err != nil {
		t.Fatalf("read gen/assets_gen.go: %v", err)
	}
	if !strings.Contains(string(gen), "data/drops.yaml") {
		t.Fatalf("manifest missing data/drops.yaml:\n%s", gen)
	}
}

func TestDataTableBuildTargetStripsNestedStructServerFieldsAndInvalidatesCache(t *testing.T) {
	type rewardV1 struct {
		Item   string  `table:"item" schema:"required"`
		Count  int     `table:"count" schema:"minimum=1"`
		Weight float64 `table:"weight,server" schema:"required,minimum=0"`
		Hint   string  `table:"hint,client"`
	}
	type questV1 struct {
		ID      string              `table:"id,key" schema:"required"`
		Rewards []rewardV1          `table:"rewards"`
		ByTier  map[string]rewardV1 `table:"by_tier"`
	}

	root := t.TempDir()
	writeProjectFile(t, root, "data/quests.yaml", `version: 1
rows:
  - id: wolves
    rewards:
      - {item: gold, count: 50, weight: 0.75, hint: shiny}
    by_tier:
      hard: {item: fang, count: 1, weight: 0.1, hint: rare}
`)

	cfg := &project.Assets{
		DataTables: []project.DataTableTarget{
			{In: "data", Out: "build/client/data", Side: "client"},
		},
	}

	reg1 := datatable.NewRegistry()
	if err := datatable.RegisterRowType[questV1](reg1, "data/quests.yaml"); err != nil {
		t.Fatal(err)
	}
	b1 := &assetbuild.Builder{Root: root, DataTables: reg1}
	rep, err := b1.Build(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Build v1: %v", err)
	}
	if rep.Count(assetbuild.Built) != 1 {
		t.Fatalf("v1 built = %d, want 1", rep.Count(assetbuild.Built))
	}
	outPath := filepath.Join(root, "build", "client", "data", "quests.yaml")
	got1, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"weight", "0.75", "0.1"} {
		if strings.Contains(string(got1), secret) {
			t.Fatalf("client quests.yaml leaked nested server field/value %q:\n%s", secret, got1)
		}
	}
	if !strings.Contains(string(got1), "hint: shiny") {
		t.Fatalf("client quests.yaml missing client nested field:\n%s", got1)
	}
	loaded, err := datatable.LoadYAML[questV1]("quests.yaml", got1)
	if err != nil {
		t.Fatalf("LoadYAML on stripped nested client table: %v", err)
	}
	if len(loaded) != 1 || len(loaded[0].Rewards) != 1 || loaded[0].Rewards[0].Weight != 0 {
		t.Fatalf("loaded = %+v", loaded)
	}

	// Second build with unchanged nested struct tags must be a cache hit.
	rep2, err := b1.Build(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Build v1 repeat: %v", err)
	}
	if rep2.Count(assetbuild.UpToDate) != 1 {
		t.Fatalf("v1 repeat up-to-date = %d, want 1", rep2.Count(assetbuild.UpToDate))
	}

	// Changing a nested struct field's side tag (marking hint server-only) with identical
	// canonical YAML MUST invalidate the cache and strip hint.
	type rewardV2 struct {
		Item   string  `table:"item" schema:"required"`
		Count  int     `table:"count" schema:"minimum=1"`
		Weight float64 `table:"weight,server" schema:"required,minimum=0"`
		Hint   string  `table:"hint,server"`
	}
	type questV2 struct {
		ID      string              `table:"id,key" schema:"required"`
		Rewards []rewardV2          `table:"rewards"`
		ByTier  map[string]rewardV2 `table:"by_tier"`
	}
	reg2 := datatable.NewRegistry()
	if err := datatable.RegisterRowType[questV2](reg2, "data/quests.yaml"); err != nil {
		t.Fatal(err)
	}
	b2 := &assetbuild.Builder{Root: root, DataTables: reg2}
	rep3, err := b2.Build(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Build v2: %v", err)
	}
	if rep3.Count(assetbuild.Built) != 1 {
		t.Fatalf("v2 built = %d, want 1 (nested side tag change must invalidate cache)", rep3.Count(assetbuild.Built))
	}
	got2, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got2), "hint") || strings.Contains(string(got2), "shiny") {
		t.Fatalf("v2 client quests.yaml leaked newly server-only nested field:\n%s", got2)
	}
}

func writeProjectFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
