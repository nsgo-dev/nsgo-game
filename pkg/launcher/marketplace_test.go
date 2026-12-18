//go:build !js && !wasm

package launcher_test

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/launcher"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func createTestGameProject(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), strings.ToLower(strings.ReplaceAll(name, " ", "-")))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	pf := &project.File{
		Version:    project.CurrentVersion,
		Name:       name,
		ID:         "dev.nsgo." + strings.ToLower(strings.ReplaceAll(name, " ", "")),
		AppVersion: "0.1.0",
		Window:     project.Window{Width: 1280, Height: 720},
	}
	raw, err := project.Encode(pf)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, project.FileName), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/testgame\n\ngo 1.27\n\nrequire github.com/nsgo-dev/nsgo v0.5.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func buildTestLibraryV2Server(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	root := t.TempDir()

	// 1. Build a real Ed25519-signed asset pack ("neon-props").
	packDir := filepath.Join(root, "packs", "neon-props")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	propData := []byte("version: 1\nname: neon-sign\n")
	if err := os.WriteFile(filepath.Join(packDir, "sign.yaml"), propData, 0o644); err != nil {
		t.Fatal(err)
	}
	m := &library.Manifest{
		Version:     library.ManifestVersion,
		Name:        "neon-props",
		Kind:        "asset",
		PackVersion: "1.3.0",
		Description: "Signed cyberpunk neon street props pack with YAML prefabs.",
		License:     "CC0-1.0",
		Files:       []string{"sign.yaml"},
	}
	mRaw, err := library.EncodeManifest(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, library.ManifestFileName), mRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	digest := library.Digest(map[string][]byte{
		library.ManifestFileName: mRaw,
		"sign.yaml":              propData,
	})

	rootKey, err := library.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	relKey, err := library.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	cert, err := library.Certify(rootKey, "indie-studio", relKey.Public().(ed25519.PublicKey), now.Add(-time.Hour), now.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	signedEntry := library.Entry{
		Name:        "neon-props",
		Kind:        "asset",
		PackVersion: "1.3.0",
		Description: "Signed cyberpunk neon street props pack with YAML prefabs.",
		Tags:        []string{"2d", "cyberpunk", "props"},
		License:     "CC0-1.0",
		Authors:     []string{"Indie Studio"},
		Homepage:    "https://example.com/neon-props",
		Source:      "packs/neon-props",
		SHA256:      digest,
		Publisher:   "indie-studio",
	}
	if err := library.SignEntry(&signedEntry, relKey, cert, now); err != nil {
		t.Fatal(err)
	}

	// 2. Build a second pack with a deliberately mismatched SHA-256 to verify tamper refusal.
	badDir := filepath.Join(root, "packs", "tampered-pack")
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatal(err)
	}
	badData := []byte("tampered")
	if err := os.WriteFile(filepath.Join(badDir, "tile.txt"), badData, 0o644); err != nil {
		t.Fatal(err)
	}
	badM := &library.Manifest{
		Version:     library.ManifestVersion,
		Name:        "tampered-pack",
		Kind:        "asset",
		PackVersion: "1.0.0",
		Description: "Pack with mismatched digest for tamper test.",
		License:     "MIT",
		Files:       []string{"tile.txt"},
	}
	badMRaw, err := library.EncodeManifest(badM)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, library.ManifestFileName), badMRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	wrongHash := sha256.Sum256([]byte("different-content"))

	// 3. Build a real library.v2 index including Publishers, Packs, and Go Plugins.
	pluginSum := sha256.Sum256([]byte("plugin-manifest"))
	idx := &library.Index{
		Version: library.IndexVersion,
		Publishers: []library.Publisher{{
			ID:   "indie-studio",
			Root: library.EncodePublicKey(rootKey.Public().(ed25519.PublicKey)),
		}},
		Packs: []library.Entry{
			signedEntry,
			{
				Name:        "tampered-pack",
				Kind:        "asset",
				PackVersion: "1.0.0",
				Description: "Pack with mismatched digest for tamper test.",
				License:     "MIT",
				Source:      "packs/tampered-pack",
				SHA256:      hex.EncodeToString(wrongHash[:]),
			},
		},
		Plugins: []library.PluginEntry{
			{
				Name:           "dialogue-pro",
				Module:         "github.com/example/dialogue-pro",
				Version:        "0.4.0",
				Engine:         ">=0.4.0 <0.5.0",
				Description:    "Branching dialogue graph editor and runtime speaker controller.",
				Tags:           []string{"dialogue", "rpg", "editor"},
				License:        "MIT",
				Authors:        []string{"Community Author"},
				Homepage:       "https://github.com/example/dialogue-pro",
				ManifestSHA256: hex.EncodeToString(pluginSum[:]),
			},
		},
	}
	idxRaw, err := library.EncodeIndex(idx)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, library.IndexFileName), idxRaw, 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(root)))
	t.Cleanup(srv.Close)
	return srv, root
}

func TestRealMarketplaceLoadsOfficialRepoIndexAndInstallsPack(t *testing.T) {
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repoRoot, "library", "index.yaml")); err != nil {
		t.Skip("official repo library/index.yaml not reachable from test working directory")
	}

	projDir := createTestGameProject(t, "Dungeon Demo")
	cfgPath := filepath.Join(t.TempDir(), "launcher.yaml")
	l := launcher.New(launcher.Options{
		ConfigPath:   cfgPath,
		RepoDir:      repoRoot,
		SeedDefaults: false,
	})
	defer l.Close()

	l.OpenImport()
	l.SetImportPath(projDir)
	l.ConfirmImport()
	if len(l.Projects()) != 1 {
		t.Fatalf("expected 1 imported project, got %d", len(l.Projects()))
	}
	projID := l.Projects()[0].ID

	l.RefreshMarketplace()
	ms := l.Marketplace()
	if len(ms.Sources) == 0 || ms.Sources[0].Error != "" {
		t.Fatalf("expected healthy official local library source, got %+v", ms.Sources)
	}
	var dungeonItem *launcher.MarketplaceItem
	for i := range ms.Items {
		if ms.Items[i].Name == "dungeon-tiles" {
			cp := ms.Items[i]
			dungeonItem = &cp
			break
		}
	}
	if dungeonItem == nil {
		t.Fatalf("expected dungeon-tiles in official library/index.yaml, got %+v", ms.Items)
	}
	if dungeonItem.Review != "official" {
		t.Fatalf("expected official review tier, got %q", dungeonItem.Review)
	}

	// Real atomic SHA-256 verified install into projDir.
	if err := l.InstallMarketplaceItem(*dungeonItem, projID); err != nil {
		t.Fatalf("InstallMarketplaceItem(dungeon-tiles) failed: %v", err)
	}
	if got := l.Marketplace().InstalledPacks["dungeon-tiles"]; got != dungeonItem.Version {
		t.Fatalf("InstalledPacks[dungeon-tiles] = %q, want %q", got, dungeonItem.Version)
	}
	packs := l.ProjectPacks()
	if len(packs) != 1 || packs[0].Name != "dungeon-tiles" {
		t.Fatalf("ProjectPacks() = %+v, want dungeon-tiles", packs)
	}
	if _, err := os.Stat(filepath.Join(projDir, packs[0].Dir)); err != nil {
		t.Fatalf("expected installed pack files under %s: %v", packs[0].Dir, err)
	}

	// Real atomic removal restores files and game.yaml.
	if err := l.RemoveProjectPack(projID, "dungeon-tiles"); err != nil {
		t.Fatalf("RemoveProjectPack(dungeon-tiles) failed: %v", err)
	}
	if len(l.ProjectPacks()) != 0 {
		t.Fatalf("expected 0 installed packs after removal, got %+v", l.ProjectPacks())
	}
}

func TestRealMarketplaceHTTPv2IndexSignedAndTamperedAndCustomSources(t *testing.T) {
	srv, _ := buildTestLibraryV2Server(t)
	projDir := createTestGameProject(t, "Cyber Quest")
	cfgPath := filepath.Join(t.TempDir(), "launcher.yaml")

	l := launcher.New(launcher.Options{
		ConfigPath:   cfgPath,
		SeedDefaults: false,
	})
	defer l.Close()

	l.OpenImport()
	l.SetImportPath(projDir)
	l.ConfirmImport()
	projID := l.Projects()[0].ID

	srcURL := srv.URL + "/index.yaml"
	if err := l.AddMarketplaceSource(srcURL); err != nil {
		t.Fatalf("AddMarketplaceSource failed: %v", err)
	}

	// Verify persistence of custom librarySources in launcher.yaml.
	reloaded, err := launcher.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig after AddMarketplaceSource: %v", err)
	}
	if len(reloaded.LibrarySources) != 1 || reloaded.LibrarySources[0] != srcURL {
		t.Fatalf("persisted LibrarySources = %v, want [%s]", reloaded.LibrarySources, srcURL)
	}

	ms := l.Marketplace()
	var neonItem, badItem, pluginItem *launcher.MarketplaceItem
	for i := range ms.Items {
		it := ms.Items[i]
		switch it.Name {
		case "neon-props":
			neonItem = &it
		case "tampered-pack":
			badItem = &it
		case "dialogue-pro":
			pluginItem = &it
		}
	}
	if neonItem == nil || !neonItem.Signed || neonItem.Publisher != "indie-studio" {
		t.Fatalf("expected signed neon-props from HTTP v2 index, got %+v", neonItem)
	}
	if pluginItem == nil || pluginItem.Kind != launcher.MarketKindPlugin || pluginItem.Module != "github.com/example/dialogue-pro" {
		t.Fatalf("expected Go plugin dialogue-pro from HTTP v2 index, got %+v", pluginItem)
	}
	if badItem == nil {
		t.Fatal("expected tampered-pack in index")
	}

	// Signed pack installs cleanly over HTTP with Ed25519 + SHA-256 verification.
	if err := l.InstallMarketplaceItem(*neonItem, projID); err != nil {
		t.Fatalf("InstallMarketplaceItem(neon-props) failed: %v", err)
	}
	neonDir := library.DefaultDir("neon-props")
	if _, err := os.Stat(filepath.Join(projDir, filepath.FromSlash(neonDir), "sign.yaml")); err != nil {
		t.Fatalf("expected neon-props sign.yaml written under %s: %v", neonDir, err)
	}

	// Tampered pack MUST be refused with digest mismatch and write ZERO files.
	if err := l.InstallMarketplaceItem(*badItem, projID); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("expected tampered-pack install to fail with digest mismatch, got err=%v", err)
	}
	badPackDir := library.DefaultDir("tampered-pack")
	if _, err := os.Stat(filepath.Join(projDir, filepath.FromSlash(badPackDir))); !os.IsNotExist(err) {
		t.Fatalf("tampered-pack must not write files on disk, stat err=%v", err)
	}

	// Removing custom source updates launcher.yaml cleanly.
	l.RemoveMarketplaceSource(srcURL)
	reloaded2, err := launcher.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded2.LibrarySources) != 0 {
		t.Fatalf("expected LibrarySources empty after removal, got %v", reloaded2.LibrarySources)
	}
}

func TestRealNewPluginScaffoldDeclarativeAndValidation(t *testing.T) {
	pluginsDir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "launcher.yaml")
	l := launcher.New(launcher.Options{
		ConfigPath:   cfgPath,
		PluginsDir:   pluginsDir,
		SeedDefaults: false,
	})
	defer l.Close()

	l.OpenNewPluginModal()
	l.SetNewPluginKind("launcher")
	l.SetNewPluginName("Bad ID!")
	if err := l.SubmitNewPlugin(); err == nil {
		t.Fatal("expected invalid plugin ID to be rejected")
	}

	l.SetNewPluginName("asset-auditor")
	l.SetNewPluginDir(pluginsDir)
	if err := l.SubmitNewPlugin(); err != nil {
		t.Fatalf("SubmitNewPlugin(launcher) failed: %v", err)
	}

	manifestPath := filepath.Join(pluginsDir, "asset-auditor", launcher.PluginManifestFileName)
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("expected scaffolded launcher-plugin.yaml: %v", err)
	}
	if _, err := launcher.ParsePluginManifest(raw); err != nil {
		t.Fatalf("scaffolded launcher-plugin.yaml failed strict parse: %v", err)
	}

	// Auto-registered in launcher requiring consent, then enables cleanly.
	found := false
	for _, p := range l.Plugins() {
		if p.ID == "asset-auditor" {
			found = true
			if p.Enabled || !p.RequireConsent {
				t.Fatalf("expected new local plugin to require consent before enabling, got %+v", p)
			}
		}
	}
	if !found {
		t.Fatal("expected asset-auditor to be registered immediately after scaffolding")
	}
	if err := l.ApprovePluginConsent("asset-auditor"); err != nil {
		t.Fatalf("ApprovePluginConsent failed: %v", err)
	}
}

func TestLauncherMarketplaceNativeVisualAcceptance(t *testing.T) {
	srv, _ := buildTestLibraryV2Server(t)
	projDir := createTestGameProject(t, "Starlight RPG")
	cfgPath := filepath.Join(t.TempDir(), "launcher.yaml")

	l := launcher.New(launcher.Options{
		ConfigPath:   cfgPath,
		SeedDefaults: false,
	})
	defer l.Close()

	l.OpenImport()
	l.SetImportPath(projDir)
	l.ConfirmImport()
	projID := l.Projects()[0].ID

	if err := l.AddMarketplaceSource(srv.URL + "/index.yaml"); err != nil {
		t.Fatal(err)
	}
	l.Navigate(launcher.ViewPlugins)
	l.SetPluginsTab("marketplace")

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return launcher.LauncherView(cx, l)
	}, nsgotest.Size(1440, 900), nsgotest.Environment(core.Environment{
		OS:    core.OSMacOS,
		Idiom: core.IdiomDesktop,
		Dark:  true,
	}))
	app.Settle()

	// 1. Real Marketplace catalog populated from HTTP library.v2 index
	app.Screenshot("marketplace/01-catalog")

	// 2. Expanded Index Sources manager drawer
	l.ToggleMarketplaceSources()
	app.Settle()
	app.Screenshot("marketplace/02-sources")
	l.ToggleMarketplaceSources()

	// 3. Click real Install on signed `neon-props` pack, then view Project Plugins & Packs tab
	for _, it := range l.Marketplace().Items {
		if it.Name == "neon-props" {
			if err := l.InstallMarketplaceItem(it, projID); err != nil {
				t.Fatalf("InstallMarketplaceItem: %v", err)
			}
			break
		}
	}
	app.Settle()
	app.Screenshot("marketplace/03-after-install")

	l.SetPluginsTab("project")
	app.Settle()
	app.Screenshot("marketplace/04-project-packs")

	// 4. Open New Plugin Scaffold modal
	l.OpenNewPluginModal()
	app.Settle()
	app.Screenshot("marketplace/05-new-plugin-modal")
}

func TestInstallMarketplaceItemAsyncReturnsWithoutWaiting(t *testing.T) {
	projDir := createTestGameProject(t, "Async Demo")
	release := make(chan struct{})
	finished := make(chan struct{})
	l := launcher.New(launcher.Options{
		ConfigPath:   filepath.Join(t.TempDir(), "launcher.yaml"),
		SeedDefaults: false,
		Hooks: launcher.Hooks{
			InstallMarketplacePack: func(string, launcher.MarketplaceItem, func(launcher.LogLevel, string)) error {
				defer close(finished)
				<-release
				return os.ErrPermission
			},
		},
	})
	defer l.Close()
	l.OpenImport()
	l.SetImportPath(projDir)
	l.ConfirmImport()
	if len(l.Projects()) != 1 {
		t.Fatalf("expected 1 imported project, got %d", len(l.Projects()))
	}
	l.SetAsyncHooks(true)

	// In async mode the install is still running when the call returns, so the call reports nil and the outcome arrives through the toast; run with -race to check that the caller never reads the goroutine's error.
	item := launcher.MarketplaceItem{ID: "pack:async", Name: "async", Kind: "asset", Version: "1.0.0"}
	if err := l.InstallMarketplaceItem(item, l.Projects()[0].ID); err != nil {
		t.Fatalf("async InstallMarketplaceItem returned %v, want nil", err)
	}
	close(release)
	<-finished
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(l.Toast(), "async") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(l.Toast(), "async") {
		t.Fatalf("expected the failure to be reported through the toast, got %q", l.Toast())
	}
}
