package modding_test

import (
	"crypto/ed25519"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo/core"
)

// ParseManifest reads and validates a mod's manifest, including built-in and dotted host capabilities the mod asks for.
func ExampleParseManifest() {
	m, err := modding.ParseManifest([]byte(`manifestVersion: 1
id: more-slimes
name: More Slimes
version: 1.2.0
entry: mod.ts
capabilities: [spawnEntity, readState, inventory.read]
gameVersion: ^1.0.0
`))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(m.ID, m.Version, m.Capabilities.Names(), m.HostCapabilities)
	fmt.Println(m.Capabilities.Has(modding.CapSpawnEntity), m.Capabilities.Has(modding.CapStorage))
	// Output:
	// more-slimes 1.2.0 [readState spawnEntity] [inventory.read]
	// true false
}

// ResolveOrder sorts mods so each loads after the mods it depends on, and refuses a dependency that is missing or of the wrong version.
func ExampleResolveOrder() {
	mods := []modding.ModManifest{
		{ID: "slime-hats", Name: "Slime Hats", Version: "1.0.0", Entry: "mod.ts", Dependencies: map[string]string{"more-slimes": ">=1.1.0"}},
		{ID: "more-slimes", Name: "More Slimes", Version: "1.2.0", Entry: "mod.ts"},
	}
	ordered, err := modding.ResolveOrder(mods)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, m := range ordered {
		fmt.Println(m.ID)
	}
	// Output:
	// more-slimes
	// slime-hats
}

// CheckConstraint tests a version against a constraint such as a manifest's gameVersion.
func ExampleCheckConstraint() {
	for _, c := range []string{"^1.2.0", ">=2.0.0", "~1.4.0"} {
		ok, err := modding.CheckConstraint("1.4.3", c)
		fmt.Println(c, ok, err)
	}
	v, _ := modding.ParseSemVer("2.0.0-beta.1")
	stable, _ := modding.ParseSemVer("2.0.0")
	fmt.Println(v, v.Compare(stable))
	// Output:
	// ^1.2.0 true <nil>
	// >=2.0.0 false <nil>
	// ~1.4.0 true <nil>
	// 2.0.0-beta.1 -1
}

// A Manager discovers mods in a directory, one per subdirectory with a mod.yaml, checks their manifests, entries and dependencies, and keeps them in load order; Disable keeps a mod from loading and, with a StorageKey, remembers that in the app's storage. Load then runs an enabled mod's entry in its TSX sandbox.
func ExampleManager() {
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()
	mods := fstest.MapFS{
		"hats/mod.yaml":   {Data: []byte("manifestVersion: 1\nid: slime-hats\nname: Slime Hats\nversion: 1.0.0\nentry: mod.ts\ndependencies:\n  more-slimes: '>=1.1.0'\n")},
		"hats/mod.ts":     {Data: []byte("export function init() {}\n")},
		"slimes/mod.yaml": {Data: []byte("manifestVersion: 1\nid: more-slimes\nname: More Slimes\nversion: 1.2.0\nentry: mod.ts\ngameVersion: ^1.0.0\n")},
		"slimes/mod.ts":   {Data: []byte("export function init() {}\n")},
	}
	opts := modding.ManagerOptions{StorageKey: "mods", GameVersion: "1.4.0"}

	m := modding.NewManager(root, opts)
	if _, err := m.DiscoverFS(mods); err != nil {
		fmt.Println(err)
		return
	}
	_ = m.Disable("slime-hats")
	m.Close()

	// A later session finds the preference in storage.
	again := modding.NewManager(root, opts)
	defer again.Close()
	if _, err := again.DiscoverFS(mods); err != nil {
		fmt.Println(err)
		return
	}
	for _, info := range again.List() {
		fmt.Println(info.Order, info.Manifest.ID, info.State, info.Enabled)
	}
	// Output:
	// 0 more-slimes discovered true
	// 1 slime-hats disabled false
}

// DefaultModLimits configures tight per-step CPU budgets and resource caps suited to real-time game loops.
func ExampleDefaultModLimits() {
	fmt.Println(
		modding.DefaultModLimits.Call,
		modding.DefaultModLimits.CallTotal,
		modding.DefaultModLimits.Nodes,
		modding.DefaultModLimits.Timers,
		modding.DefaultStepOverrunLimit,
	)
	// Output:
	// 10ms 250ms 4096 256 3
}

// SandboxCapabilities reports whether preemptive interruption, memory quotas, or Web iframe isolation are available on the current platform.
func ExampleSandboxCapabilities() {
	caps := modding.SandboxCapabilities()
	_ = caps.CanInterrupt
	_ = caps.MemoryQuota
	_ = caps.WebIsolated
}

// Manager.SetLoadOrder reorders independent mods, persists the order under StorageKey,
// and updates ContentOwner and ContentConflicts immediately while additive YAML merging
// combines disjoint l10n keys cleanly.
func ExampleManager_SetLoadOrder() {
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()
	mods := fstest.MapFS{
		"a/mod.yaml":       {Data: []byte("manifestVersion: 2\nid: mod-a\nname: Mod A\nversion: 1.0.0\ncontributes:\n  assets: assets\n  l10n: l10n\n  l10nMerge: additive\n")},
		"a/assets/art.txt": {Data: []byte("from-a")},
		"a/l10n/en.yaml":   {Data: []byte("version: 1\nlocale: en\nstrings:\n  a: Alpha\n")},
		"b/mod.yaml":       {Data: []byte("manifestVersion: 2\nid: mod-b\nname: Mod B\nversion: 1.0.0\ncontributes:\n  assets: assets\n  l10n: l10n\n  l10nMerge: additive\n")},
		"b/assets/art.txt": {Data: []byte("from-b")},
		"b/l10n/en.yaml":   {Data: []byte("version: 1\nlocale: en\nstrings:\n  b: Beta\n")},
	}
	m := modding.NewManager(root, modding.ManagerOptions{StorageKey: "mods"})
	defer m.Close()
	_, _ = m.DiscoverFS(mods)
	_ = m.LoadAll()
	_ = m.SetLoadOrder([]string{"mod-b", "mod-a"})

	owner, _ := m.ContentOwner("assets/art.txt")
	conflicts := m.ContentConflicts()
	enData, _ := fs.ReadFile(m.ContentFS(), "l10n/en.yaml")
	fmt.Println("order:", m.LoadOrder())
	fmt.Println("owner:", owner)
	fmt.Println("conflicts:", len(conflicts), conflicts[0].Path, conflicts[0].Winner)
	fmt.Print(string(enData))
	// Output:
	// order: [mod-b mod-a]
	// owner: mod-a
	// conflicts: 1 assets/art.txt mod-a
	// # yaml-language-server: $schema=https://nsgo.games/schemas/l10n.v1.json
	// version: 1
	// locale: en
	// strings:
	//   a: Alpha
	//   b: Beta
}

// PackDirWithOptions signs a deterministic .zip mod archive with Ed25519, and
// Manager.InstallZip verifies the signature and zip bounds before installing.
func ExamplePackDirWithOptions() {
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()

	tmp, err := os.MkdirTemp("", "nsgo-mod-example-*")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(tmp)

	modDir := filepath.Join(tmp, "pack")
	_ = os.MkdirAll(filepath.Join(modDir, "assets"), 0o755)
	_ = os.WriteFile(filepath.Join(modDir, "mod.yaml"), []byte("manifestVersion: 2\nid: com.example.pack\nname: Pack\nversion: 1.0.0\ncontributes:\n  assets: assets\n"), 0o644)
	_ = os.WriteFile(filepath.Join(modDir, "assets", "note.txt"), []byte("verified"), 0o644)

	// Deterministic seed for example output only; real callers use crypto/rand.
	priv := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	pub := priv.Public().(ed25519.PublicKey)

	zipPath := filepath.Join(tmp, "pack.zip")
	if err := modding.PackDirWithOptions(modDir, zipPath, modding.PackOptions{PrivateKey: priv}); err != nil {
		fmt.Println(err)
		return
	}
	m := modding.NewManager(root, modding.ManagerOptions{})
	defer m.Close()
	installed, err := m.InstallZip(zipPath, modding.InstallZipOptions{
		TrustedKeys: []ed25519.PublicKey{pub},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(installed.ID, installed.Version)
	// Output:
	// com.example.pack 1.0.0
}
