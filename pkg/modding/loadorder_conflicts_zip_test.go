package modding_test

import (
	"archive/zip"
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestManagerSetLoadOrderPersistenceAndDependencies(t *testing.T) {
	fsys := modFS(map[string]string{
		"alpha/mod.yaml": "manifestVersion: 2\nid: mod-alpha\nname: Alpha\nversion: 1.0.0\nentry: mod.js\ncapabilities: [readState, writeState]\ncontributes:\n  assets: assets\n",
		"alpha/mod.js": `import { onEvent, getState, setState } from "game";
onEvent("ping", () => {
  const prev = getState("trace") || "";
  setState("trace", prev + "A");
});`,
		"alpha/assets/banner.txt": "alpha",

		"beta/mod.yaml": "manifestVersion: 2\nid: mod-beta\nname: Beta\nversion: 1.0.0\nentry: mod.js\ncapabilities: [readState, writeState]\ncontributes:\n  assets: assets\n",
		"beta/mod.js": `import { onEvent, getState, setState } from "game";
onEvent("ping", () => {
  const prev = getState("trace") || "";
  setState("trace", prev + "B");
});`,
		"beta/assets/banner.txt": "beta",

		"gamma/mod.yaml": "manifestVersion: 2\nid: mod-gamma\nname: Gamma\nversion: 1.0.0\nentry: mod.js\ncapabilities: [readState, writeState]\ncontributes:\n  assets: assets\n",
		"gamma/mod.js": `import { onEvent, getState, setState } from "game";
onEvent("ping", () => {
  const prev = getState("trace") || "";
  setState("trace", prev + "G");
});`,
		"gamma/assets/banner.txt": "gamma",
	})

	opts := modding.ManagerOptions{StorageKey: "test-mods-order"}

	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := modding.NewManager(cx, opts)
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatalf("DiscoverFS: %v", err)
		}
		if err := mgr.LoadAll(); err != nil {
			t.Fatalf("LoadAll: %v", err)
		}

		// Default alphabetical order: alpha -> beta -> gamma (gamma wins banner.txt).
		if got := mgr.LoadOrder(); !slices.Equal(got, []string{"mod-alpha", "mod-beta", "mod-gamma"}) {
			t.Fatalf("default LoadOrder = %v", got)
		}
		if owner, ok := mgr.ContentOwner("assets/banner.txt"); !ok || owner != "mod-gamma" {
			t.Fatalf("default ContentOwner = (%q, %v), want (mod-gamma, true)", owner, ok)
		}

		// Reorder independent mods: gamma -> alpha (unlisted beta falls after in alphabetical order).
		if err := mgr.SetLoadOrder([]string{"mod-gamma", "", "mod-gamma", "mod-alpha", "future-mod"}); err != nil {
			t.Fatalf("SetLoadOrder: %v", err)
		}
		wantOrder := []string{"mod-gamma", "mod-alpha", "mod-beta"}
		if got := mgr.LoadOrder(); !slices.Equal(got, wantOrder) {
			t.Fatalf("LoadOrder after SetLoadOrder = %v, want %v", got, wantOrder)
		}
		for i, id := range wantOrder {
			info, ok := mgr.Info(id)
			if !ok || info.Order != i {
				t.Fatalf("Info(%q).Order = %d, want %d", id, info.Order, i)
			}
		}

		// Event dispatch and ContentFS reflect the new order immediately.
		mgr.SetState("trace", "")
		mgr.Emit("ping", nil)
		if trace, _ := mgr.GetState("trace"); trace != "GAB" {
			t.Fatalf("event trace = %v, want GAB", trace)
		}
		if owner, ok := mgr.ContentOwner("assets/banner.txt"); !ok || owner != "mod-beta" {
			t.Fatalf("reordered ContentOwner = (%q, %v), want (mod-beta, true)", owner, ok)
		}
		if data, err := fs.ReadFile(mgr.ContentFS(), "assets/banner.txt"); err != nil || string(data) != "beta" {
			t.Fatalf("ContentFS(assets/banner.txt) = (%q, %v), want beta", data, err)
		}

		// Close and reopen a new Manager with the same StorageKey -> persisted order survives.
		mgr.Close()
		again := modding.NewManager(cx, opts)
		defer again.Close()
		discovered, err := again.DiscoverFS(fsys)
		if err != nil {
			t.Fatalf("second DiscoverFS: %v", err)
		}
		gotIDs := []string{discovered[0].ID, discovered[1].ID, discovered[2].ID}
		if !slices.Equal(gotIDs, wantOrder) {
			t.Fatalf("persisted DiscoverFS order = %v, want %v", gotIDs, wantOrder)
		}

		// Resetting load order restores alphabetical tie-breaking.
		if err := again.SetLoadOrder(nil); err != nil {
			t.Fatalf("SetLoadOrder(nil): %v", err)
		}
		if got := again.LoadOrder(); !slices.Equal(got, []string{"mod-alpha", "mod-beta", "mod-gamma"}) {
			t.Fatalf("reset LoadOrder = %v, want alphabetical", got)
		}
		return core.View{}
	})
}

func TestManagerSetLoadOrderRespectsHardDependencies(t *testing.T) {
	fsys := modFS(map[string]string{
		"base/mod.yaml":     "manifestVersion: 2\nid: core-lib\nname: Core\nversion: 1.0.0\ncontributes:\n  assets: assets\n",
		"base/assets/a.txt": "base",

		"child/mod.yaml":     "manifestVersion: 2\nid: child-mod\nname: Child\nversion: 1.0.0\ndependencies:\n  core-lib: ^1.0.0\ncontributes:\n  assets: assets\n",
		"child/assets/b.txt": "child",

		"addon/mod.yaml":     "manifestVersion: 2\nid: addon-mod\nname: Addon\nversion: 1.0.0\noptionalDependencies:\n  child-mod: ^1.0.0\ncontributes:\n  assets: assets\n",
		"addon/assets/c.txt": "addon",

		"indep/mod.yaml":     "manifestVersion: 2\nid: indep-mod\nname: Independent\nversion: 1.0.0\ncontributes:\n  assets: assets\n",
		"indep/assets/d.txt": "indep",
	})

	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := modding.NewManager(cx, modding.ManagerOptions{})
		defer mgr.Close()
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatalf("DiscoverFS: %v", err)
		}
		// User asks for addon before child before core-lib, and indep before core-lib.
		// Hard/optional dependency edges MUST keep core-lib -> child-mod -> addon-mod,
		// while indep-mod (independent) moves ahead of core-lib.
		if err := mgr.SetLoadOrder([]string{"addon-mod", "child-mod", "indep-mod", "core-lib"}); err != nil {
			t.Fatalf("SetLoadOrder: %v", err)
		}
		got := mgr.LoadOrder()
		want := []string{"indep-mod", "core-lib", "child-mod", "addon-mod"}
		if !slices.Equal(got, want) {
			t.Fatalf("LoadOrder = %v, want %v", got, want)
		}
		return core.View{}
	})
}

func TestAdditiveL10nAndDataTableMergingAndContentConflicts(t *testing.T) {
	type weaponRow struct {
		ID     string `table:"id,key"`
		Damage int    `table:"damage"`
		Rarity string `table:"rarity"`
	}

	fsys := modFS(map[string]string{
		"mod-a/mod.yaml": `manifestVersion: 2
id: mod-a
name: Mod A
version: 1.0.0
contributes:
  assets: assets
  l10n: locales
  datatables: tables
`,
		"mod-a/assets/hero.txt":   "hero-a",
		"mod-a/assets/only-a.txt": "only-a",
		"mod-a/locales/en.yaml": `version: 1
locale: en
strings:
  menu.play: Play
  shared.title: From A
plurals:
  coins:
    one: "{count} coin"
    other: "{count} coins"
`,
		"mod-a/tables/weapons.yaml": `version: 1
rows:
  - id: sword
    damage: 10
    rarity: common
  - id: bow
    damage: 8
    rarity: common
`,

		"mod-b/mod.yaml": `manifestVersion: 2
id: mod-b
name: Mod B
version: 1.0.0
contributes:
  assets: assets
  l10n: locales
  datatables: tables
  l10nMerge: additive
  datatablesMerge: additive
`,
		"mod-b/assets/hero.txt": "hero-b",
		"mod-b/locales/en.yaml": `version: 1
locale: en
strings:
  menu.quit: Quit
  shared.title: From B
plurals:
  gems:
    one: "{count} gem"
    other: "{count} gems"
`,
		"mod-b/tables/weapons.yaml": `version: 1
rows:
  - id: sword
    damage: 25
    rarity: rare
  - id: axe
    damage: 18
    rarity: uncommon
`,
	})

	var mgr *modding.Manager
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = modding.NewManager(cx, modding.ManagerOptions{})
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatalf("DiscoverFS: %v", err)
		}
		if err := mgr.LoadAll(); err != nil {
			t.Fatalf("LoadAll: %v", err)
		}
		return core.View{}
	})
	defer mgr.Close()

	cfs := mgr.ContentFS()
	if err := fstest.TestFS(cfs,
		"assets/hero.txt",
		"assets/only-a.txt",
		"l10n/en.yaml",
		"datatables/weapons.yaml",
	); err != nil {
		t.Fatalf("fstest.TestFS(ContentFS) with additive merges: %v", err)
	}

	// Verify merged l10n loads cleanly in pkg/l10n with disjoint keys preserved and shared key won by mod-b.
	l10nBytes, err := fs.ReadFile(cfs, "l10n/en.yaml")
	if err != nil {
		t.Fatalf("ReadFile(l10n/en.yaml): %v", err)
	}
	cat := l10n.NewCatalog("en")
	if err := cat.LoadYAML(l10nBytes); err != nil {
		t.Fatalf("l10n.LoadYAML on merged file: %v\n%s", err, l10nBytes)
	}
	if got := cat.T("en", "menu.play"); got != "Play" {
		t.Errorf("menu.play = %q, want Play", got)
	}
	if got := cat.T("en", "menu.quit"); got != "Quit" {
		t.Errorf("menu.quit = %q, want Quit", got)
	}
	if got := cat.T("en", "shared.title"); got != "From B" {
		t.Errorf("shared.title = %q, want From B", got)
	}
	if got := cat.Plural("en", "coins", 2); got != "2 coins" {
		t.Errorf("coins plural = %q, want 2 coins", got)
	}
	if got := cat.Plural("en", "gems", 1); got != "1 gem" {
		t.Errorf("gems plural = %q, want 1 gem", got)
	}

	// Verify merged datatable loads cleanly in pkg/datatable with bow preserved, sword overridden, axe added.
	dtBytes, err := fs.ReadFile(cfs, "datatables/weapons.yaml")
	if err != nil {
		t.Fatalf("ReadFile(datatables/weapons.yaml): %v", err)
	}
	rows, err := datatable.LoadYAML[weaponRow]("weapons.yaml", dtBytes)
	if err != nil {
		t.Fatalf("datatable.LoadYAML on merged file: %v\n%s", err, dtBytes)
	}
	wantRows := []weaponRow{
		{ID: "sword", Damage: 25, Rarity: "rare"},
		{ID: "bow", Damage: 8, Rarity: "common"},
		{ID: "axe", Damage: 18, Rarity: "uncommon"},
	}
	if !slices.Equal(rows, wantRows) {
		t.Fatalf("merged rows = %+v, want %+v", rows, wantRows)
	}

	// Verify ContentOwner.
	if owner, ok := mgr.ContentOwner("assets/hero.txt"); !ok || owner != "mod-b" {
		t.Errorf("ContentOwner(assets/hero.txt) = (%q, %v), want (mod-b, true)", owner, ok)
	}
	if owner, ok := mgr.ContentOwner("assets/only-a.txt"); !ok || owner != "mod-a" {
		t.Errorf("ContentOwner(assets/only-a.txt) = (%q, %v), want (mod-a, true)", owner, ok)
	}
	if _, ok := mgr.ContentOwner("assets"); ok {
		t.Errorf("ContentOwner(directory) should be false")
	}
	if _, ok := mgr.ContentOwner("../escape"); ok {
		t.Errorf("ContentOwner(invalid path) should be false")
	}

	// Verify ContentConflicts reports exact whole-file and key/row collisions only.
	conflicts := mgr.ContentConflicts()
	wantConflicts := []modding.ContentConflict{
		{Path: "assets/hero.txt", Category: "assets", Key: "", Mods: []string{"mod-a", "mod-b"}, Winner: "mod-b"},
		{Path: "datatables/weapons.yaml", Category: "datatables", Key: "rows.sword", Mods: []string{"mod-a", "mod-b"}, Winner: "mod-b"},
		{Path: "l10n/en.yaml", Category: "l10n", Key: "strings.shared.title", Mods: []string{"mod-a", "mod-b"}, Winner: "mod-b"},
	}
	if len(conflicts) != len(wantConflicts) {
		t.Fatalf("ContentConflicts = %+v, want %+v", conflicts, wantConflicts)
	}
	for i := range wantConflicts {
		if conflicts[i].Path != wantConflicts[i].Path ||
			conflicts[i].Category != wantConflicts[i].Category ||
			conflicts[i].Key != wantConflicts[i].Key ||
			conflicts[i].Winner != wantConflicts[i].Winner ||
			!slices.Equal(conflicts[i].Mods, wantConflicts[i].Mods) {
			t.Errorf("conflict[%d] = %+v, want %+v", i, conflicts[i], wantConflicts[i])
		}
	}
}

func TestAdditiveDisjointMergeReportsZeroConflictsAndHostOptIn(t *testing.T) {
	fsys := modFS(map[string]string{
		"a/mod.yaml":          "manifestVersion: 2\nid: mod-a\nname: A\nversion: 1.0.0\ncontributes:\n  l10n: l10n\n  datatables: tables\n",
		"a/l10n/en.yaml":      "version: 1\nlocale: en\nstrings:\n  a.hello: Hello\n",
		"a/tables/items.yaml": "version: 1\nrows:\n  - code: potion\n    cost: 10\n",

		"b/mod.yaml":          "manifestVersion: 2\nid: mod-b\nname: B\nversion: 1.0.0\ncontributes:\n  l10n: l10n\n  datatables: tables\n",
		"b/l10n/en.yaml":      "version: 1\nlocale: en\nstrings:\n  b.bye: Bye\n",
		"b/tables/items.yaml": "version: 1\nrows:\n  - code: elixir\n    cost: 50\n",
	})

	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := modding.NewManager(cx, modding.ManagerOptions{
			MergeYAML:     true,
			DataTableKeys: map[string]string{"items.yaml": "code"},
		})
		defer mgr.Close()
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatalf("DiscoverFS: %v", err)
		}
		if err := mgr.LoadAll(); err != nil {
			t.Fatalf("LoadAll: %v", err)
		}
		if conflicts := mgr.ContentConflicts(); len(conflicts) != 0 {
			t.Fatalf("disjoint additive merge reported conflicts: %+v", conflicts)
		}
		enBytes, err := fs.ReadFile(mgr.ContentFS(), "l10n/en.yaml")
		if err != nil {
			t.Fatalf("ReadFile(l10n/en.yaml): %v", err)
		}
		if !strings.Contains(string(enBytes), "a.hello: Hello") || !strings.Contains(string(enBytes), "b.bye: Bye") {
			t.Fatalf("merged l10n missing keys:\n%s", enBytes)
		}
		itemsBytes, err := fs.ReadFile(mgr.ContentFS(), "datatables/items.yaml")
		if err != nil {
			t.Fatalf("ReadFile(datatables/items.yaml): %v", err)
		}
		if !strings.Contains(string(itemsBytes), "code: potion") || !strings.Contains(string(itemsBytes), "code: elixir") {
			t.Fatalf("merged items missing rows:\n%s", itemsBytes)
		}
		return core.View{}
	})
}

func TestManifestContributesMergeValidation(t *testing.T) {
	valid := modding.SchemaComment(modding.ManifestVersion) + `
manifestVersion: 2
id: com.example.patch
name: Patch
version: 1.0.0
contributes:
  l10n: locales
  datatables: tables
  l10nMerge: additive
  datatablesMerge: additive
`
	m, err := modding.ParseManifest([]byte(valid))
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	if m.Contributes.L10nMerge != modding.MergeAdditive || m.Contributes.DataTablesMerge != modding.MergeAdditive {
		t.Fatalf("merge modes = (%q, %q), want additive", m.Contributes.L10nMerge, m.Contributes.DataTablesMerge)
	}
	out, err := modding.EncodeManifest(m)
	if err != nil {
		t.Fatalf("EncodeManifest: %v", err)
	}
	if string(out) != valid {
		t.Fatalf("round-trip mismatch:\n%s\nwant:\n%s", out, valid)
	}

	invalidCases := []struct {
		name string
		yaml string
	}{
		{"invalid l10nMerge enum", "manifestVersion: 2\nid: a\nname: A\nversion: 1.0.0\ncontributes:\n  l10n: l10n\n  l10nMerge: overwrite\n"},
		{"l10nMerge without l10n", "manifestVersion: 2\nid: a\nname: A\nversion: 1.0.0\ncontributes:\n  assets: assets\n  l10nMerge: additive\n"},
		{"datatablesMerge without datatables", "manifestVersion: 2\nid: a\nname: A\nversion: 1.0.0\ncontributes:\n  assets: assets\n  datatablesMerge: additive\n"},
		{"invalid datatablesMerge enum", "manifestVersion: 2\nid: a\nname: A\nversion: 1.0.0\ncontributes:\n  datatables: dt\n  datatablesMerge: append\n"},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := modding.ParseManifest([]byte(tc.yaml)); !errors.Is(err, modding.ErrInvalidManifest) {
				t.Fatalf("ParseManifest = %v, want ErrInvalidManifest", err)
			}
		})
	}
}

func TestCheckModDirReportsSiblingContentConflicts(t *testing.T) {
	modsDir := t.TempDir()
	modA := filepath.Join(modsDir, "mod-a")
	modB := filepath.Join(modsDir, "mod-b")
	if err := os.MkdirAll(filepath.Join(modA, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(modB, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(modA, "mod.yaml"), "manifestVersion: 2\nid: mod-a\nname: Mod A\nversion: 1.0.0\ncontributes:\n  assets: assets\n")
	writeFile(t, filepath.Join(modA, "assets", "hero.png"), "a")
	writeFile(t, filepath.Join(modB, "mod.yaml"), "manifestVersion: 2\nid: mod-b\nname: Mod B\nversion: 1.0.0\ncontributes:\n  assets: assets\n")
	writeFile(t, filepath.Join(modB, "assets", "hero.png"), "b")

	rep, err := modding.CheckModDir(modA, modding.CheckOptions{ModsDir: modsDir})
	if err != nil {
		t.Fatalf("CheckModDir: %v", err)
	}
	if !rep.OK() {
		t.Fatalf("CheckModDir should only warn on content conflicts, got errors: %+v", rep.Errors())
	}
	if len(rep.ContentConflicts) != 1 || rep.ContentConflicts[0].Path != "assets/hero.png" || rep.ContentConflicts[0].Winner != "mod-b" {
		t.Fatalf("ContentConflicts = %+v, want assets/hero.png won by mod-b", rep.ContentConflicts)
	}
	if len(rep.Warnings()) == 0 {
		t.Fatalf("expected content conflict warning in diagnostics")
	}
}

func TestPackDirSignedAndInstallZipVerification(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	modDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(modDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(modDir, "mod.yaml"), `manifestVersion: 2
id: com.example.signed-mod
name: Signed Mod
version: 1.2.0
entry: mod.js
capabilities: [writeState]
contributes:
  assets: assets
`)
	writeFile(t, filepath.Join(modDir, "mod.js"), `import { setState } from "game"; setState("signedLoaded", true);`)
	writeFile(t, filepath.Join(modDir, "assets", "hello.txt"), "hello-signed")

	zipA := filepath.Join(t.TempDir(), "signed-a.zip")
	zipB := filepath.Join(t.TempDir(), "signed-b.zip")
	if err := modding.PackDirWithOptions(modDir, zipA, modding.PackOptions{PrivateKey: priv}); err != nil {
		t.Fatalf("PackDirWithOptions(a): %v", err)
	}
	if err := modding.PackDirWithOptions(modDir, zipB, modding.PackOptions{PrivateKey: priv}); err != nil {
		t.Fatalf("PackDirWithOptions(b): %v", err)
	}
	bytesA, _ := os.ReadFile(zipA)
	bytesB, _ := os.ReadFile(zipB)
	if !bytes.Equal(bytesA, bytesB) {
		t.Fatal("signed PackDirWithOptions is not deterministic")
	}

	// Validly signed zip installs cleanly with TrustedKeys, both in-memory and extracted to DestDir.
	extractDir := filepath.Join(t.TempDir(), "extracted")
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := modding.NewManager(cx, modding.ManagerOptions{})
		defer mgr.Close()

		m, err := mgr.InstallZip(zipA, modding.InstallZipOptions{
			TrustedKeys: []ed25519.PublicKey{pub},
			DestDir:     extractDir,
		})
		if err != nil {
			t.Fatalf("InstallZip(valid signed): %v", err)
		}
		if m.ID != "com.example.signed-mod" || m.Version != "1.2.0" {
			t.Fatalf("installed manifest = %+v", m)
		}
		if err := mgr.LoadAll(); err != nil {
			t.Fatalf("LoadAll: %v", err)
		}
		if v, _ := mgr.GetState("signedLoaded"); v != true {
			t.Fatalf("signedLoaded = %v, want true", v)
		}
		if b, err := fs.ReadFile(mgr.ContentFS(), "assets/hello.txt"); err != nil || string(b) != "hello-signed" {
			t.Fatalf("ContentFS(assets/hello.txt) = (%q, %v)", b, err)
		}
		if _, err := os.Stat(filepath.Join(extractDir, "mod.yaml")); err != nil {
			t.Fatalf("expected extracted mod.yaml in DestDir: %v", err)
		}

		// Untrusted key must fail with ErrInvalidSignature.
		if _, err := mgr.InstallZip(zipA, modding.InstallZipOptions{
			TrustedKeys: []ed25519.PublicKey{otherPub},
		}); !errors.Is(err, modding.ErrInvalidSignature) {
			t.Fatalf("InstallZip(untrusted key) = %v, want ErrInvalidSignature", err)
		}

		// RequireSignature with no TrustedKeys must fail with ErrInvalidSignature.
		if _, err := mgr.InstallZip(zipA, modding.InstallZipOptions{
			RequireSignature: true,
		}); !errors.Is(err, modding.ErrInvalidSignature) {
			t.Fatalf("InstallZip(RequireSignature without TrustedKeys) = %v, want ErrInvalidSignature", err)
		}
		return core.View{}
	})

	// Unsigned zip fails when TrustedKeys or RequireSignature is set, succeeds otherwise.
	unsignedZip := filepath.Join(t.TempDir(), "unsigned.zip")
	if err := modding.PackDir(modDir, unsignedZip); err != nil {
		t.Fatal(err)
	}
	if _, err := modding.VerifyZip(unsignedZip, modding.InstallZipOptions{TrustedKeys: []ed25519.PublicKey{pub}}); !errors.Is(err, modding.ErrUnsignedArchive) {
		t.Fatalf("VerifyZip(unsigned with TrustedKeys) = %v, want ErrUnsignedArchive", err)
	}
	if _, err := modding.VerifyZip(unsignedZip, modding.InstallZipOptions{RequireSignature: true}); !errors.Is(err, modding.ErrUnsignedArchive) {
		t.Fatalf("VerifyZip(unsigned with RequireSignature) = %v, want ErrUnsignedArchive", err)
	}
	if _, err := modding.VerifyZip(unsignedZip, modding.InstallZipOptions{}); err != nil {
		t.Fatalf("VerifyZip(unsigned allowed) = %v", err)
	}

	// Tampered file content inside signed zip fails even without TrustedKeys.
	tamperedZip := filepath.Join(t.TempDir(), "tampered.zip")
	rewriteZipWithMutation(t, zipA, tamperedZip, func(name string, data []byte) ([]byte, bool) {
		if name == "assets/hello.txt" {
			return []byte("tampered!"), true
		}
		return data, true
	}, nil)
	if _, err := modding.VerifyZip(tamperedZip, modding.InstallZipOptions{TrustedKeys: []ed25519.PublicKey{pub}}); !errors.Is(err, modding.ErrInvalidSignature) {
		t.Fatalf("VerifyZip(tampered content) = %v, want ErrInvalidSignature", err)
	}
	if _, err := modding.VerifyZip(tamperedZip, modding.InstallZipOptions{}); !errors.Is(err, modding.ErrInvalidSignature) {
		t.Fatalf("VerifyZip(tampered content, no TrustedKeys) = %v, want ErrInvalidSignature", err)
	}

	// Extra unsigned file added to signed zip fails with ErrInvalidSignature.
	extraFileZip := filepath.Join(t.TempDir(), "extra.zip")
	rewriteZipWithMutation(t, zipA, extraFileZip, nil, map[string][]byte{"assets/smuggled.txt": []byte("evil")})
	if _, err := modding.VerifyZip(extraFileZip, modding.InstallZipOptions{TrustedKeys: []ed25519.PublicKey{pub}}); !errors.Is(err, modding.ErrInvalidSignature) {
		t.Fatalf("VerifyZip(extra unsigned file) = %v, want ErrInvalidSignature", err)
	}

	// Removed signed file fails with ErrInvalidSignature.
	removedFileZip := filepath.Join(t.TempDir(), "removed.zip")
	rewriteZipWithMutation(t, zipA, removedFileZip, func(name string, data []byte) ([]byte, bool) {
		if name == "assets/hello.txt" {
			return nil, false
		}
		return data, true
	}, nil)
	if _, err := modding.VerifyZip(removedFileZip, modding.InstallZipOptions{TrustedKeys: []ed25519.PublicKey{pub}}); !errors.Is(err, modding.ErrInvalidSignature) {
		t.Fatalf("VerifyZip(removed signed file) = %v, want ErrInvalidSignature", err)
	}
}

func TestInstallZipRejectsZipSlipSymlinksDuplicatesAndZipBombs(t *testing.T) {
	validManifest := []byte("manifestVersion: 2\nid: evil\nname: Evil\nversion: 1.0.0\nentry: mod.js\n")

	slipPaths := []string{
		"../escape.txt",
		"assets/../../escape.txt",
		"/etc/passwd",
		`assets\evil.txt`,
		"C:evil.txt",
		"bad\x00name.txt",
	}
	for _, p := range slipPaths {
		t.Run("zipslip/"+p, func(t *testing.T) {
			buf := buildCustomZip(t, []customZipEntry{
				{name: "mod.yaml", data: validManifest},
				{name: "mod.js", data: []byte("export {};")},
				{name: p, data: []byte("pwned")},
			})
			dest := filepath.Join(t.TempDir(), "out")
			nsgotest.Start(t, func(cx *core.Scope) core.Node {
				mgr := modding.NewManager(cx, modding.ManagerOptions{})
				defer mgr.Close()
				_, err := mgr.InstallZipReader(bytes.NewReader(buf), int64(len(buf)), modding.InstallZipOptions{DestDir: dest})
				if !errors.Is(err, modding.ErrUnsafePath) {
					t.Fatalf("InstallZipReader(%q) = %v, want ErrUnsafePath", p, err)
				}
				return core.View{}
			})
			if _, err := os.Stat(dest); !os.IsNotExist(err) {
				t.Fatalf("DestDir should not be created on rejected zip")
			}
		})
	}

	t.Run("symlink entry rejected", func(t *testing.T) {
		buf := buildCustomZip(t, []customZipEntry{
			{name: "mod.yaml", data: validManifest},
			{name: "mod.js", data: []byte("export {};")},
			{name: "link.txt", data: []byte("/etc/passwd"), mode: os.ModeSymlink | 0o777},
		})
		if _, err := modding.VerifyZipReader(bytes.NewReader(buf), int64(len(buf)), modding.InstallZipOptions{}); !errors.Is(err, modding.ErrUnsafePath) {
			t.Fatalf("VerifyZipReader(symlink) = %v, want ErrUnsafePath", err)
		}
	})

	t.Run("duplicate entry rejected", func(t *testing.T) {
		buf := buildCustomZip(t, []customZipEntry{
			{name: "mod.yaml", data: validManifest},
			{name: "mod.js", data: []byte("export {};")},
			{name: "mod.js", data: []byte("export const evil = 1;")},
		})
		if _, err := modding.VerifyZipReader(bytes.NewReader(buf), int64(len(buf)), modding.InstallZipOptions{}); !errors.Is(err, modding.ErrUnsafePath) {
			t.Fatalf("VerifyZipReader(duplicate) = %v, want ErrUnsafePath", err)
		}
	})

	t.Run("max files exceeded", func(t *testing.T) {
		entries := []customZipEntry{
			{name: "mod.yaml", data: validManifest},
			{name: "mod.js", data: []byte("export {};")},
			{name: "a.txt", data: []byte("1")},
			{name: "b.txt", data: []byte("2")},
		}
		buf := buildCustomZip(t, entries)
		if _, err := modding.VerifyZipReader(bytes.NewReader(buf), int64(len(buf)), modding.InstallZipOptions{MaxFiles: 3}); !errors.Is(err, modding.ErrArchiveTooLarge) {
			t.Fatalf("VerifyZipReader(MaxFiles) = %v, want ErrArchiveTooLarge", err)
		}
	})

	t.Run("zip bomb exceeds MaxBytes", func(t *testing.T) {
		// 256 KiB of zeros compresses to a few hundred bytes in the archive.
		bomb := bytes.Repeat([]byte("A"), 256<<10)
		buf := buildCustomZip(t, []customZipEntry{
			{name: "mod.yaml", data: validManifest},
			{name: "mod.js", data: []byte("export {};")},
			{name: "bomb.bin", data: bomb},
		})
		if _, err := modding.VerifyZipReader(bytes.NewReader(buf), int64(len(buf)), modding.InstallZipOptions{MaxBytes: 8 << 10}); !errors.Is(err, modding.ErrArchiveTooLarge) {
			t.Fatalf("VerifyZipReader(MaxBytes bomb) = %v, want ErrArchiveTooLarge", err)
		}
		if _, err := modding.VerifyZipReader(bytes.NewReader(buf), int64(len(buf)), modding.InstallZipOptions{MaxFileBytes: 4 << 10}); !errors.Is(err, modding.ErrArchiveTooLarge) {
			t.Fatalf("VerifyZipReader(MaxFileBytes bomb) = %v, want ErrArchiveTooLarge", err)
		}
	})
}

func TestParsePrivateAndPublicKeyFormats(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	pkix, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}

	privFormats := [][]byte{
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}),
		[]byte("ed25519-secret:" + base64.StdEncoding.EncodeToString(priv.Seed())),
		[]byte(hex.EncodeToString(priv.Seed())),
		[]byte(hex.EncodeToString(priv)),
		[]byte(base64.StdEncoding.EncodeToString(priv)),
	}
	for i, raw := range privFormats {
		got, err := modding.ParsePrivateKey(raw)
		if err != nil || !got.Equal(priv) {
			t.Errorf("ParsePrivateKey[%d] = (%v, %v)", i, got != nil, err)
		}
	}

	pubFormats := [][]byte{
		pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pkix}),
		[]byte("ed25519:" + base64.StdEncoding.EncodeToString(pub)),
		[]byte(hex.EncodeToString(pub)),
		[]byte(base64.StdEncoding.EncodeToString(pub)),
	}
	for i, raw := range pubFormats {
		got, err := modding.ParsePublicKey(raw)
		if err != nil || !got.Equal(pub) {
			t.Errorf("ParsePublicKey[%d] = (%v, %v)", i, got != nil, err)
		}
	}
}

type customZipEntry struct {
	name string
	data []byte
	mode os.FileMode
}

func buildCustomZip(t *testing.T, entries []customZipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func rewriteZipWithMutation(t *testing.T, srcPath, dstPath string, mutate func(name string, data []byte) ([]byte, bool), extra map[string][]byte) {
	t.Helper()
	zr, err := zip.OpenReader(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		var data bytes.Buffer
		if _, err := data.ReadFrom(rc); err != nil {
			_ = rc.Close()
			t.Fatal(err)
		}
		_ = rc.Close()
		b := data.Bytes()
		if mutate != nil {
			var keep bool
			b, keep = mutate(f.Name, b)
			if !keep {
				continue
			}
		}
		w, err := zw.Create(f.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	for name, b := range extra {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dstPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestInstallZipDestDirAtomicUpgradeAndRollback(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	// Build v1 signed zip with assets/old.txt and assets/shared.txt.
	srcV1 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(srcV1, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(srcV1, "mod.yaml"), "manifestVersion: 2\nid: com.example.upgrade\nname: Upgrade\nversion: 1.0.0\ncontributes:\n  assets: assets\n")
	writeFile(t, filepath.Join(srcV1, "assets", "old.txt"), "stale-v1")
	writeFile(t, filepath.Join(srcV1, "assets", "shared.txt"), "v1")
	zipV1 := filepath.Join(t.TempDir(), "v1.zip")
	if err := modding.PackDirWithOptions(srcV1, zipV1, modding.PackOptions{PrivateKey: priv}); err != nil {
		t.Fatal(err)
	}

	// Build v2 signed zip that removes old.txt and updates shared.txt.
	srcV2 := t.TempDir()
	if err := os.MkdirAll(filepath.Join(srcV2, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(srcV2, "mod.yaml"), "manifestVersion: 2\nid: com.example.upgrade\nname: Upgrade\nversion: 2.0.0\ncontributes:\n  assets: assets\n")
	writeFile(t, filepath.Join(srcV2, "assets", "shared.txt"), "v2")
	writeFile(t, filepath.Join(srcV2, "assets", "new.txt"), "fresh-v2")
	zipV2 := filepath.Join(t.TempDir(), "v2.zip")
	if err := modding.PackDirWithOptions(srcV2, zipV2, modding.PackOptions{PrivateKey: priv}); err != nil {
		t.Fatal(err)
	}

	// Build tampered v3 zip to test failure leaves v2 untouched on disk.
	tamperedV3 := filepath.Join(t.TempDir(), "v3-bad.zip")
	rewriteZipWithMutation(t, zipV2, tamperedV3, func(name string, data []byte) ([]byte, bool) {
		if name == "assets/shared.txt" {
			return []byte("corrupted"), true
		}
		return data, true
	}, nil)

	destDir := filepath.Join(t.TempDir(), "installed-mod")
	opts := modding.InstallZipOptions{
		TrustedKeys: []ed25519.PublicKey{pub},
		DestDir:     destDir,
	}

	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr := modding.NewManager(cx, modding.ManagerOptions{})
		defer mgr.Close()

		if _, err := mgr.InstallZip(zipV1, opts); err != nil {
			t.Fatalf("InstallZip(v1): %v", err)
		}
		if _, err := os.Stat(filepath.Join(destDir, "assets", "old.txt")); err != nil {
			t.Fatalf("v1 old.txt missing: %v", err)
		}

		// Upgrade into the same DestDir -> old.txt MUST be removed cleanly.
		if _, err := mgr.InstallZip(zipV2, opts); err != nil {
			t.Fatalf("InstallZip(v2): %v", err)
		}
		if _, err := os.Stat(filepath.Join(destDir, "assets", "old.txt")); !os.IsNotExist(err) {
			t.Fatalf("stale v1 file old.txt survived upgrade into DestDir")
		}
		if got, err := os.ReadFile(filepath.Join(destDir, "assets", "shared.txt")); err != nil || string(got) != "v2" {
			t.Fatalf("shared.txt after upgrade = (%q, %v), want v2", got, err)
		}
		if got, err := os.ReadFile(filepath.Join(destDir, "assets", "new.txt")); err != nil || string(got) != "fresh-v2" {
			t.Fatalf("new.txt after upgrade = (%q, %v), want fresh-v2", got, err)
		}

		// Failed install over existing DestDir must leave v2 intact on disk and in Manager.
		if _, err := mgr.InstallZip(tamperedV3, opts); !errors.Is(err, modding.ErrInvalidSignature) {
			t.Fatalf("InstallZip(tamperedV3) = %v, want ErrInvalidSignature", err)
		}
		if got, err := os.ReadFile(filepath.Join(destDir, "assets", "shared.txt")); err != nil || string(got) != "v2" {
			t.Fatalf("DestDir corrupted after failed install: (%q, %v)", got, err)
		}
		info, ok := mgr.Info("com.example.upgrade")
		if !ok || info.Manifest.Version != "2.0.0" {
			t.Fatalf("Manager mod altered after failed install: %+v", info)
		}
		return core.View{}
	})
}

func TestInstallZipHardenedSmugglingUTF8SpecialModesSpoofedHeaderAndEmptyDirs(t *testing.T) {
	validManifest := []byte("manifestVersion: 2\nid: test-sec\nname: Sec\nversion: 1.0.0\nentry: mod.js\n")

	t.Run("case-folded duplicate rejected", func(t *testing.T) {
		buf := buildCustomZip(t, []customZipEntry{
			{name: "mod.yaml", data: validManifest},
			{name: "mod.js", data: []byte("export {};")},
			{name: "Mod.js", data: []byte("export const evil = 1;")},
		})
		if _, err := modding.VerifyZipReader(bytes.NewReader(buf), int64(len(buf)), modding.InstallZipOptions{}); !errors.Is(err, modding.ErrUnsafePath) {
			t.Fatalf("VerifyZipReader(case collision) = %v, want ErrUnsafePath", err)
		}
	})

	t.Run("non-UTF-8 entry name rejected", func(t *testing.T) {
		buf := buildCustomZip(t, []customZipEntry{
			{name: "mod.yaml", data: validManifest},
			{name: "mod.js", data: []byte("export {};")},
			{name: "bad-\xff\xfe.txt", data: []byte("x")},
		})
		if _, err := modding.VerifyZipReader(bytes.NewReader(buf), int64(len(buf)), modding.InstallZipOptions{}); !errors.Is(err, modding.ErrUnsafePath) {
			t.Fatalf("VerifyZipReader(non-UTF-8) = %v, want ErrUnsafePath", err)
		}
	})

	t.Run("trailing slash with special mode rejected", func(t *testing.T) {
		buf := buildCustomZip(t, []customZipEntry{
			{name: "mod.yaml", data: validManifest},
			{name: "mod.js", data: []byte("export {};")},
			{name: "pipe/", data: nil, mode: os.ModeNamedPipe | 0o600},
		})
		if _, err := modding.VerifyZipReader(bytes.NewReader(buf), int64(len(buf)), modding.InstallZipOptions{}); !errors.Is(err, modding.ErrUnsafePath) {
			t.Fatalf("VerifyZipReader(special mode trailing slash) = %v, want ErrUnsafePath", err)
		}
	})

	t.Run("spoofed small header zip bomb rejected without full decompression", func(t *testing.T) {
		// Create a valid zip with a 64 KiB entry, then patch the central directory
		// header to lie that uncompressed size is 16 bytes (< MaxFileBytes).
		// Go's archive/zip checksumReader rejects streams exceeding declared UncompressedSize64
		// with zip.ErrFormat before decompressing the full payload.
		bomb := bytes.Repeat([]byte("Z"), 64<<10)
		buf := buildCustomZip(t, []customZipEntry{
			{name: "mod.yaml", data: validManifest},
			{name: "mod.js", data: []byte("export {};")},
			{name: "bomb.bin", data: bomb},
		})
		patched := spoofZipUncompressedSize(t, buf, "bomb.bin", 16)
		_, err := modding.VerifyZipReader(bytes.NewReader(patched), int64(len(patched)), modding.InstallZipOptions{
			MaxFileBytes: 4 << 10,
			MaxBytes:     8 << 10,
		})
		if !errors.Is(err, zip.ErrFormat) && !errors.Is(err, modding.ErrArchiveTooLarge) {
			t.Fatalf("VerifyZipReader(spoofed bomb) = %v, want zip.ErrFormat or ErrArchiveTooLarge", err)
		}
	})

	t.Run("cumulative multi-file bytes rejected by streaming LimitReader", func(t *testing.T) {
		// Each file individually fits MaxFileBytes (4 KiB), but the second file crosses
		// the cumulative MaxBytes (4 KiB) cap via io.LimitReader during streaming read.
		chunk := bytes.Repeat([]byte("B"), 3<<10)
		buf := buildCustomZip(t, []customZipEntry{
			{name: "mod.yaml", data: validManifest},
			{name: "mod.js", data: []byte("export {};")},
			{name: "part1.bin", data: chunk},
			{name: "part2.bin", data: chunk},
		})
		_, err := modding.VerifyZipReader(bytes.NewReader(buf), int64(len(buf)), modding.InstallZipOptions{
			MaxFileBytes: 4 << 10,
			MaxBytes:     4 << 10,
		})
		if !errors.Is(err, modding.ErrArchiveTooLarge) {
			t.Fatalf("VerifyZipReader(cumulative MaxBytes) = %v, want ErrArchiveTooLarge", err)
		}
	})

	t.Run("empty declared contributes directory preserved through PackDir and InstallZip", func(t *testing.T) {
		src := t.TempDir()
		if err := os.MkdirAll(filepath.Join(src, "assets"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(src, "mod.yaml"), "manifestVersion: 2\nid: com.example.empty-assets\nname: Empty Assets\nversion: 1.0.0\ncontributes:\n  assets: assets\n")

		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		zipPath := filepath.Join(t.TempDir(), "empty-assets.zip")
		if err := modding.PackDirWithOptions(src, zipPath, modding.PackOptions{PrivateKey: priv}); err != nil {
			t.Fatalf("PackDirWithOptions: %v", err)
		}
		dest := filepath.Join(t.TempDir(), "extracted-empty")
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr := modding.NewManager(cx, modding.ManagerOptions{})
			defer mgr.Close()
			if _, err := mgr.InstallZip(zipPath, modding.InstallZipOptions{
				TrustedKeys: []ed25519.PublicKey{pub},
				DestDir:     dest,
			}); err != nil {
				t.Fatalf("InstallZip(empty contributes dir): %v", err)
			}
			if err := mgr.LoadAll(); err != nil {
				t.Fatalf("LoadAll: %v", err)
			}
			return core.View{}
		})
		fi, err := os.Stat(filepath.Join(dest, "assets"))
		if err != nil || !fi.IsDir() {
			t.Fatalf("extracted assets dir = (%v, %v), want directory", fi, err)
		}
	})
}

func spoofZipUncompressedSize(t *testing.T, raw []byte, targetName string, fakeSize uint32) []byte {
	t.Helper()
	out := slices.Clone(raw)
	patchedCD := false
	for i := 0; i+46 < len(out); i++ {
		if bytes.Equal(out[i:i+4], []byte{0x50, 0x4b, 0x01, 0x02}) {
			nameLen := int(binary.LittleEndian.Uint16(out[i+28 : i+30]))
			if i+46+nameLen <= len(out) && string(out[i+46:i+46+nameLen]) == targetName {
				// Patch the central directory uncompressed size (Go's zip.Writer uses bit-3
				// data descriptors so the local header keeps size 0 while archive/zip exposes
				// the central directory's UncompressedSize64).
				binary.LittleEndian.PutUint32(out[i+24:i+28], fakeSize)
				patchedCD = true
			}
		}
	}
	if !patchedCD {
		t.Fatalf("failed to patch central directory header for %q", targetName)
	}
	return out
}

func TestKeyParsingAndSigningNegativeCases(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecPrivDER, _ := x509.MarshalPKCS8PrivateKey(ecKey)
	ecPubDER, _ := x509.MarshalPKIXPublicKey(&ecKey.PublicKey)
	edPrivDER, _ := x509.MarshalPKCS8PrivateKey(priv)
	edPubDER, _ := x509.MarshalPKIXPublicKey(pub)

	// Corrupt 64-byte private key: valid seed + mismatched public half.
	mismatched := slices.Clone(priv)
	mismatched[len(mismatched)-1] ^= 0xff

	badPrivs := map[string][]byte{
		"empty":              []byte("   "),
		"invalid base64":     []byte("not!valid!base64"),
		"wrong length":       []byte(hex.EncodeToString(make([]byte, 16))),
		"invalid PEM":        []byte("-----BEGIN PRIVATE KEY-----\nnot-pem\n"),
		"wrong PEM key type": pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecPrivDER}),
		"trailing PEM data":  append(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: edPrivDER}), []byte("TRAILING")...),
		"mismatched 64-byte": []byte(hex.EncodeToString(mismatched)),
	}
	for name, raw := range badPrivs {
		t.Run("priv/"+name, func(t *testing.T) {
			if _, err := modding.ParsePrivateKey(raw); err == nil {
				t.Fatalf("ParsePrivateKey(%s) succeeded, want error", name)
			}
		})
	}

	// PackDirWithOptions must also refuse a mismatched 64-byte private key directly.
	modDir := t.TempDir()
	writeFile(t, filepath.Join(modDir, "mod.yaml"), "manifestVersion: 2\nid: k\nname: K\nversion: 1.0.0\nentry: mod.js\n")
	writeFile(t, filepath.Join(modDir, "mod.js"), "export {};")
	if err := modding.PackDirWithOptions(modDir, filepath.Join(t.TempDir(), "k.zip"), modding.PackOptions{PrivateKey: mismatched}); !errors.Is(err, modding.ErrInvalidSignature) {
		t.Fatalf("PackDirWithOptions(mismatched key) = %v, want ErrInvalidSignature", err)
	}

	badPubs := map[string][]byte{
		"empty":              []byte(""),
		"invalid base64":     []byte("!!!"),
		"wrong length":       []byte(base64.StdEncoding.EncodeToString(make([]byte, 16))),
		"invalid PEM":        []byte("-----BEGIN PUBLIC KEY-----\n???\n"),
		"wrong PEM key type": pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: ecPubDER}),
		"trailing PEM data":  append(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: edPubDER}), []byte("EXTRA")...),
	}
	for name, raw := range badPubs {
		t.Run("pub/"+name, func(t *testing.T) {
			if _, err := modding.ParsePublicKey(raw); err == nil {
				t.Fatalf("ParsePublicKey(%s) succeeded, want error", name)
			}
		})
	}
}

func TestSetLoadOrderStorageAtomicityPanelsAndLifecycle(t *testing.T) {
	t.Run("storage error leaves Manager order untouched", func(t *testing.T) {
		store := core.NewStoreWithQuota(nil, 4) // Too small for load-order JSON array
		root := core.NewRoot(core.RootOptions{Storage: store})
		defer root.Dispose()

		fsys := modFS(map[string]string{
			"a/mod.yaml": "manifestVersion: 2\nid: mod-a\nname: A\nversion: 1.0.0\nentry: mod.js\n",
			"a/mod.js":   "export {};",
			"b/mod.yaml": "manifestVersion: 2\nid: mod-b\nname: B\nversion: 1.0.0\nentry: mod.js\n",
			"b/mod.js":   "export {};",
		})
		mgr := modding.NewManager(root, modding.ManagerOptions{StorageKey: "mods"})
		defer mgr.Close()
		if _, err := mgr.DiscoverFS(fsys); err != nil {
			t.Fatal(err)
		}
		if err := mgr.SetLoadOrder([]string{"mod-b", "mod-a"}); err == nil {
			t.Fatal("SetLoadOrder expected storage quota error, got nil")
		}
		if got := mgr.LoadOrder(); !slices.Equal(got, []string{"mod-a", "mod-b"}) {
			t.Fatalf("LoadOrder mutated after storage failure: %v", got)
		}
	})

	t.Run("Panels order and persisted order across Install, InstallZip, and Reload", func(t *testing.T) {
		modADir := t.TempDir()
		writeFile(t, filepath.Join(modADir, "mod.yaml"), "manifestVersion: 2\nid: mod-a\nname: A\nversion: 1.0.0\nentry: mod.tsx\ncapabilities: [ui]\n")
		writeFile(t, filepath.Join(modADir, "mod.tsx"), `import { Text } from "nsgo"; import { mountPanel } from "game"; mountPanel("pa", () => <Text>A</Text>, "hud");`)

		modBDir := t.TempDir()
		writeFile(t, filepath.Join(modBDir, "mod.yaml"), "manifestVersion: 2\nid: mod-b\nname: B\nversion: 1.0.0\nentry: mod.tsx\ncapabilities: [ui]\n")
		writeFile(t, filepath.Join(modBDir, "mod.tsx"), `import { Text } from "nsgo"; import { mountPanel } from "game"; mountPanel("pb", () => <Text>B</Text>, "hud");`)
		modBZip := filepath.Join(t.TempDir(), "mod-b.zip")
		if err := modding.PackDir(modBDir, modBZip); err != nil {
			t.Fatal(err)
		}

		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			opts := modding.ManagerOptions{StorageKey: "mods-panel-order"}
			mgr := modding.NewManager(cx, opts)
			// Persist order before installing anything.
			if err := mgr.SetLoadOrder([]string{"mod-b", "mod-a"}); err != nil {
				t.Fatal(err)
			}
			mgr.Close()

			mgr2 := modding.NewManager(cx, opts)
			defer mgr2.Close()
			if _, err := mgr2.Install(modADir); err != nil {
				t.Fatalf("Install(mod-a): %v", err)
			}
			if _, err := mgr2.InstallZip(modBZip, modding.InstallZipOptions{}); err != nil {
				t.Fatalf("InstallZip(mod-b): %v", err)
			}
			if got := mgr2.LoadOrder(); !slices.Equal(got, []string{"mod-b", "mod-a"}) {
				t.Fatalf("LoadOrder after Install+InstallZip = %v, want [mod-b mod-a]", got)
			}
			if err := mgr2.LoadAll(); err != nil {
				t.Fatalf("LoadAll: %v", err)
			}
			panels := mgr2.Panels("hud")
			if len(panels) != 2 || panels[0].ModID != "mod-b" || panels[1].ModID != "mod-a" {
				t.Fatalf("Panels before reorder = %+v, want [mod-b, mod-a]", panels)
			}

			// Reorder and verify Panels() updates immediately and survives Reload.
			if err := mgr2.SetLoadOrder([]string{"mod-a", "mod-b"}); err != nil {
				t.Fatal(err)
			}
			panels = mgr2.Panels("hud")
			if len(panels) != 2 || panels[0].ModID != "mod-a" || panels[1].ModID != "mod-b" {
				t.Fatalf("Panels after reorder = %+v, want [mod-a, mod-b]", panels)
			}
			if err := mgr2.Reload("mod-a"); err != nil {
				t.Fatalf("Reload(mod-a): %v", err)
			}
			if got := mgr2.LoadOrder(); !slices.Equal(got, []string{"mod-a", "mod-b"}) {
				t.Fatalf("LoadOrder after Reload = %v, want [mod-a mod-b]", got)
			}
			return core.View{}
		})
	})
}

func TestContentMergeEdgeCasesCollisionsSymlinksAndConcurrency(t *testing.T) {
	t.Run("duplicate datatable row key within single mod refuses merge", func(t *testing.T) {
		fsys := modFS(map[string]string{
			"a/mod.yaml":      "manifestVersion: 2\nid: mod-a\nname: A\nversion: 1.0.0\ncontributes:\n  datatables: dt\n",
			"a/dt/items.yaml": "version: 1\nrows:\n  - id: sword\n    dmg: 10\n",
			"b/mod.yaml":      "manifestVersion: 2\nid: mod-b\nname: B\nversion: 1.0.0\ncontributes:\n  datatables: dt\n  datatablesMerge: additive\n",
			"b/dt/items.yaml": "version: 1\nrows:\n  - id: axe\n    dmg: 12\n  - id: axe\n    dmg: 15\n",
		})
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr := modding.NewManager(cx, modding.ManagerOptions{})
			defer mgr.Close()
			_, _ = mgr.DiscoverFS(fsys)
			_ = mgr.LoadAll()
			// Merge refused -> falls back to whole-file override + whole-file conflict (Key == "").
			conflicts := mgr.ContentConflicts()
			if len(conflicts) != 1 || conflicts[0].Path != "datatables/items.yaml" || conflicts[0].Key != "" {
				t.Fatalf("conflicts = %+v, want whole-file fallback conflict", conflicts)
			}
			data, _ := fs.ReadFile(mgr.ContentFS(), "datatables/items.yaml")
			if strings.Contains(string(data), "sword") {
				t.Fatalf("invalid duplicate-key layer should not merge base rows:\n%s", data)
			}
			return core.View{}
		})
	})

	t.Run("l10n invalid intra-file validation and locale mismatch fallback", func(t *testing.T) {
		badCases := map[string]string{
			"empty key":           "version: 1\nlocale: en\nstrings:\n  \"\": Bad\n",
			"empty plural forms":  "version: 1\nlocale: en\nplurals:\n  coins: {}\n",
			"strings/plurals dup": "version: 1\nlocale: en\nstrings:\n  coins: Coin\nplurals:\n  coins:\n    other: Coins\n",
			"locale mismatch":     "version: 1\nlocale: fr\nstrings:\n  b: Bonjour\n",
		}
		for name, badYAML := range badCases {
			t.Run(name, func(t *testing.T) {
				fsys := modFS(map[string]string{
					"a/mod.yaml":     "manifestVersion: 2\nid: mod-a\nname: A\nversion: 1.0.0\ncontributes:\n  l10n: l10n\n",
					"a/l10n/en.yaml": "version: 1\nlocale: en\nstrings:\n  a: Alpha\n",
					"b/mod.yaml":     "manifestVersion: 2\nid: mod-b\nname: B\nversion: 1.0.0\ncontributes:\n  l10n: l10n\n  l10nMerge: additive\n",
					"b/l10n/en.yaml": badYAML,
				})
				nsgotest.Start(t, func(cx *core.Scope) core.Node {
					mgr := modding.NewManager(cx, modding.ManagerOptions{})
					defer mgr.Close()
					_, _ = mgr.DiscoverFS(fsys)
					_ = mgr.LoadAll()
					conflicts := mgr.ContentConflicts()
					if len(conflicts) != 1 || conflicts[0].Key != "" {
						t.Fatalf("conflicts = %+v, want whole-file fallback conflict", conflicts)
					}
					return core.View{}
				})
			})
		}
	})

	t.Run("3-layer chain replace then additive and MergeYAML opt-out", func(t *testing.T) {
		fsys := modFS(map[string]string{
			"a/mod.yaml":     "manifestVersion: 2\nid: mod-a\nname: A\nversion: 1.0.0\ncontributes:\n  l10n: l10n\n",
			"a/l10n/en.yaml": "version: 1\nlocale: en\nstrings:\n  fromA: A\n",
			"b/mod.yaml":     "manifestVersion: 2\nid: mod-b\nname: B\nversion: 1.0.0\ncontributes:\n  l10n: l10n\n  l10nMerge: replace\n",
			"b/l10n/en.yaml": "version: 1\nlocale: en\nstrings:\n  fromB: B\n",
			"c/mod.yaml":     "manifestVersion: 2\nid: mod-c\nname: C\nversion: 1.0.0\ncontributes:\n  l10n: l10n\n  l10nMerge: additive\n",
			"c/l10n/en.yaml": "version: 1\nlocale: en\nstrings:\n  fromC: C\n",
		})
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr := modding.NewManager(cx, modding.ManagerOptions{MergeYAML: true})
			defer mgr.Close()
			_, _ = mgr.DiscoverFS(fsys)
			_ = mgr.LoadAll()
			data, err := fs.ReadFile(mgr.ContentFS(), "l10n/en.yaml")
			if err != nil {
				t.Fatal(err)
			}
			// mod-b explicitly opted out with replace, so fromA is dropped while mod-c merges onto mod-b.
			if strings.Contains(string(data), "fromA") || !strings.Contains(string(data), "fromB: B") || !strings.Contains(string(data), "fromC: C") {
				t.Fatalf("unexpected 3-layer merged output:\n%s", data)
			}
			// Whole-file override between mod-a and mod-b is reported.
			conflicts := mgr.ContentConflicts()
			if len(conflicts) != 1 || conflicts[0].Winner != "mod-b" || !slices.Equal(conflicts[0].Mods, []string{"mod-a", "mod-b"}) {
				t.Fatalf("conflicts = %+v, want whole-file override [mod-a, mod-b]", conflicts)
			}
			// Disabling mod-b leaves mod-a + mod-c (additive) -> zero conflicts!
			if err := mgr.Disable("mod-b"); err != nil {
				t.Fatal(err)
			}
			if got := mgr.ContentConflicts(); len(got) != 0 {
				t.Fatalf("conflicts after Disable(mod-b) = %+v, want empty", got)
			}
			return core.View{}
		})
	})

	t.Run("file vs directory collision and Unload clears conflicts", func(t *testing.T) {
		fsys := modFS(map[string]string{
			"a/mod.yaml":           "manifestVersion: 2\nid: mod-a\nname: A\nversion: 1.0.0\ncontributes:\n  assets: assets\n",
			"a/assets/thing":       "file-content",
			"b/mod.yaml":           "manifestVersion: 2\nid: mod-b\nname: B\nversion: 1.0.0\ncontributes:\n  assets: assets\n",
			"b/assets/thing/x.txt": "dir-child",
		})
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr := modding.NewManager(cx, modding.ManagerOptions{})
			defer mgr.Close()
			_, _ = mgr.DiscoverFS(fsys)
			_ = mgr.LoadAll()
			conflicts := mgr.ContentConflicts()
			if len(conflicts) != 1 || conflicts[0].Path != "assets/thing" {
				t.Fatalf("conflicts = %+v, want file-vs-dir conflict on assets/thing", conflicts)
			}
			if err := mgr.Unload("mod-b"); err != nil {
				t.Fatal(err)
			}
			if got := mgr.ContentConflicts(); len(got) != 0 {
				t.Fatalf("conflicts after Unload = %+v, want empty", got)
			}
			return core.View{}
		})
	})

	t.Run("confined symlinked subdirectory indexed for ContentOwner and ContentConflicts", func(t *testing.T) {
		if runtime.GOOS == "js" {
			t.Skip("symlinks require OS filesystem")
		}
		modsDir := t.TempDir()
		modA := filepath.Join(modsDir, "mod-a")
		if err := os.MkdirAll(filepath.Join(modA, "shared"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(modA, "assets"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(modA, "mod.yaml"), "manifestVersion: 2\nid: mod-a\nname: A\nversion: 1.0.0\ncontributes:\n  assets: assets\n")
		writeFile(t, filepath.Join(modA, "shared", "hero.txt"), "from-symlink-dir")
		if err := os.Symlink(filepath.Join("..", "shared"), filepath.Join(modA, "assets", "sprites")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}

		modB := filepath.Join(modsDir, "mod-b")
		if err := os.MkdirAll(filepath.Join(modB, "assets", "sprites"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(modB, "mod.yaml"), "manifestVersion: 2\nid: mod-b\nname: B\nversion: 1.0.0\ncontributes:\n  assets: assets\n")
		writeFile(t, filepath.Join(modB, "assets", "sprites", "hero.txt"), "from-b")

		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr := modding.NewManager(cx, modding.ManagerOptions{})
			defer mgr.Close()
			if _, err := mgr.Discover(modsDir); err != nil {
				t.Fatalf("Discover: %v", err)
			}
			if err := mgr.LoadAll(); err != nil {
				t.Fatalf("LoadAll: %v", err)
			}
			conflicts := mgr.ContentConflicts()
			if len(conflicts) != 1 || conflicts[0].Path != "assets/sprites/hero.txt" || !slices.Equal(conflicts[0].Mods, []string{"mod-a", "mod-b"}) {
				t.Fatalf("conflicts with confined symlink dir = %+v", conflicts)
			}
			if owner, ok := mgr.ContentOwner("assets/sprites/hero.txt"); !ok || owner != "mod-b" {
				t.Fatalf("ContentOwner = (%q, %v), want (mod-b, true)", owner, ok)
			}
			return core.View{}
		})
	})

	t.Run("concurrent ContentFS reads with SetLoadOrder under race detector", func(t *testing.T) {
		fsys := modFS(map[string]string{
			"a/mod.yaml":     "manifestVersion: 2\nid: mod-a\nname: A\nversion: 1.0.0\ncontributes:\n  assets: assets\n  l10n: l10n\n  l10nMerge: additive\n",
			"a/assets/x.txt": "A",
			"a/l10n/en.yaml": "version: 1\nlocale: en\nstrings:\n  a: A\n",
			"b/mod.yaml":     "manifestVersion: 2\nid: mod-b\nname: B\nversion: 1.0.0\ncontributes:\n  assets: assets\n  l10n: l10n\n  l10nMerge: additive\n",
			"b/assets/x.txt": "B",
			"b/l10n/en.yaml": "version: 1\nlocale: en\nstrings:\n  b: B\n",
		})
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr := modding.NewManager(cx, modding.ManagerOptions{})
			defer mgr.Close()
			_, _ = mgr.DiscoverFS(fsys)
			_ = mgr.LoadAll()
			cfs := mgr.ContentFS()

			var wg sync.WaitGroup
			stop := make(chan struct{})
			for range 4 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for {
						select {
						case <-stop:
							return
						default:
							_, _ = fs.ReadFile(cfs, "assets/x.txt")
							_, _ = fs.ReadFile(cfs, "l10n/en.yaml")
							_, _ = mgr.ContentOwner("assets/x.txt")
							_ = mgr.ContentConflicts()
						}
					}
				}()
			}
			for i := range 20 {
				if i%2 == 0 {
					_ = mgr.SetLoadOrder([]string{"mod-b", "mod-a"})
				} else {
					_ = mgr.SetLoadOrder([]string{"mod-a", "mod-b"})
				}
			}
			close(stop)
			wg.Wait()
			return core.View{}
		})
	})
}
