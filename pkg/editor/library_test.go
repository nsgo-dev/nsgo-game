package editor_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// repoLibrary is the shared library in this repository's library directory.
var repoLibrary = filepath.Join("..", "..", "library")

// openLibrary opens the library at location, failing the test on an error.
func openLibrary(t *testing.T, location string) *library.Library {
	t.Helper()
	lib, err := library.Open(context.Background(), location)
	if err != nil {
		t.Fatal(err)
	}
	return lib
}

// TestLibraryPanelInstallsAndRemovesAPack installs the shared library's sample asset pack from the library panel: its files land in the project, game.yaml records it and autoloads its atlas, and the panel shows it installed until Remove takes it out again.
func TestLibraryPanelInstallsAndRemovesAPack(t *testing.T) {
	dir := writeBareProject(t, "Bare")
	ed := newTestEditor(t)
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.Library = openLibrary(t, repoLibrary)
	ed.SetLibraryPanelOpen(true)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))

	if got := strings.TrimSpace(allText(app.Find("id:library-install-dungeon-tiles"))); got != "Install" {
		t.Fatalf("the install button reads %q", got)
	}
	if app.Enabled("id:library-remove-dungeon-tiles") {
		t.Fatal("Remove is enabled for a pack the project has not installed")
	}
	app.Press("id:library-install-dungeon-tiles")
	app.Settle()

	if !strings.Contains(ed.Status, "Installed pack dungeon-tiles 1.0.0 into packs/dungeon-tiles") {
		t.Fatalf("status = %q", ed.Status)
	}
	if _, err := os.Stat(filepath.Join(dir, "packs", "dungeon-tiles", "tiles.png")); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(filepath.Join(dir, project.FileName))
	if err != nil {
		t.Fatal(err)
	}
	f := project.MustParse(saved)
	if f.FindPack("dungeon-tiles") == nil || !reflect.DeepEqual(f.Autoload.Resources, []project.Entry{{Name: "dungeon-tiles", Path: "packs/dungeon-tiles/tiles.json"}}) {
		t.Fatalf("saved game.yaml:\n%s", saved)
	}
	if ed.ProjectDirty() || ed.History.CanUndo() {
		t.Fatalf("after the install the project is dirty (%v) or has undo steps (%v)", ed.ProjectDirty(), ed.History.CanUndo())
	}
	if got := strings.TrimSpace(allText(app.Find("id:library-install-dungeon-tiles"))); got != "Installed" || app.Enabled("id:library-install-dungeon-tiles") {
		t.Fatalf("after the install the button reads %q, enabled %v", got, app.Enabled("id:library-install-dungeon-tiles"))
	}
	if got := allText(app.Find("id:library-version-dungeon-tiles")); !strings.Contains(got, "installed 1.0.0") {
		t.Fatalf("the pack's line reads %q", got)
	}

	app.Press("id:library-remove-dungeon-tiles")
	app.Settle()
	if ed.Project.Packs != nil || !strings.Contains(ed.Status, "Removed pack dungeon-tiles") {
		t.Fatalf("after Remove: packs %+v, status %q", ed.Project.Packs, ed.Status)
	}
	if _, err := os.Stat(filepath.Join(dir, "packs")); !os.IsNotExist(err) {
		t.Fatalf("Remove left the pack's directory: %v", err)
	}
	if got := strings.TrimSpace(allText(app.Find("id:library-install-dungeon-tiles"))); got != "Install" {
		t.Fatalf("after Remove the button reads %q", got)
	}
}

// writePluginLibrary writes a library holding a plugin pack that turns on the sample health plugin and an editor plugin this editor lacks, and returns its directory.
func writePluginLibrary(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	packDir := filepath.Join(dir, "packs", "health-tools")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "version: 1\nname: health-tools\nkind: plugin\npackVersion: 0.2.0\ndescription: Health editing.\nlicense: MIT\nplugins: [health, paths]\n"
	if err := os.WriteFile(filepath.Join(packDir, library.ManifestFileName), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := library.ReadPack(os.DirFS(packDir), ".")
	if err != nil {
		t.Fatal(err)
	}
	idx := &library.Index{Version: library.IndexVersion, Packs: []library.Entry{{
		Name: "health-tools", Kind: project.PackPlugin, PackVersion: "0.2.0", Description: "Health editing.", License: "MIT", Source: "packs/health-tools", SHA256: p.Digest(),
	}}}
	data, err := library.EncodeIndex(idx)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, library.IndexFileName), data, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestInstallPackRequiresListedPlugins refuses installing a plugin pack when game.yaml lacks a plugin it names (hinting to run game plugin add), and installs cleanly when all named plugins are listed under plugins:.
func TestInstallPackRequiresListedPlugins(t *testing.T) {
	lib := openLibrary(t, writePluginLibrary(t))
	p, err := lib.Fetch(context.Background(), "health-tools")
	if err != nil {
		t.Fatal(err)
	}
	// Without plugins listed in game.yaml, InstallPack refuses with a hint to run game plugin add.
	edEmpty := newPluginEditor(t, writePluginProject(t))
	if err := edEmpty.InstallPack(p); err == nil || !strings.Contains(err.Error(), "game plugin add") {
		t.Fatalf("InstallPack without plugins = %v, want error hinting game plugin add", err)
	}

	// With both plugins listed in game.yaml, InstallPack succeeds, reports missing binary plugin paths, and RemovePack keeps plugins: intact.
	ed := newPluginEditor(t, writePluginProject(t, "health", "paths"))
	if err := ed.InstallPack(p); err != nil {
		t.Fatal(err)
	}
	if got := ed.ActivePlugins(); !slices.Equal(got, []string{"health"}) {
		t.Fatalf("ActivePlugins = %v, want health", got)
	}
	if !strings.Contains(ed.Status, "plugins not built into this editor: paths") {
		t.Fatalf("status = %q", ed.Status)
	}
	if err := ed.InstallPack(p); err != nil || !strings.Contains(ed.Status, "already installed") {
		t.Fatalf("installing it again = %v, status %q", err, ed.Status)
	}
	if err := ed.RemovePack("health-tools"); err != nil {
		t.Fatal(err)
	}
	if got := ed.ActivePlugins(); !slices.Equal(got, []string{"health"}) {
		t.Fatalf("after pack removal ActivePlugins = %v, want [health] kept", got)
	}
}

// TestInstallPackRefusesWhatItCannotSave checks that a pack is not installed without a project or over unsaved project edits, and that a refused install changes nothing.
func TestInstallPackRefusesWhatItCannotSave(t *testing.T) {
	p, err := openLibrary(t, repoLibrary).Fetch(context.Background(), "dungeon-tiles")
	if err != nil {
		t.Fatal(err)
	}
	ed := newTestEditor(t)
	if err := ed.InstallPack(p); !errors.Is(err, editor.ErrNoProject) {
		t.Fatalf("without a project: %v", err)
	}
	dir := writeBareProject(t, "Bare")
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if err := ed.EditProject("rename", func(f *project.File) { f.Name = "Renamed" }); err != nil {
		t.Fatal(err)
	}
	if err := ed.InstallPack(p); !errors.Is(err, editor.ErrProjectDirty) {
		t.Fatalf("over unsaved edits: %v", err)
	}
	if err := ed.RemovePack("dungeon-tiles"); !errors.Is(err, editor.ErrProjectDirty) {
		t.Fatalf("removing over unsaved edits: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "packs")); !os.IsNotExist(err) {
		t.Fatalf("a refused install wrote files: %v", err)
	}
	if err := ed.SaveProject(); err != nil {
		t.Fatal(err)
	}
	if err := ed.RemovePack("dungeon-tiles"); err == nil {
		t.Fatal("removing a pack that is not installed succeeded")
	}
}

// remoteLibrary serves the shared library over http from a test server whose pack files report on inFlight once received and then wait for release, or for their request to be cancelled, which they then report on cancelled. A pack file named in missing is not found.
func remoteLibrary(t *testing.T, missing string) (lib *library.Library, release func(), inFlight, cancelled <-chan struct{}) {
	t.Helper()
	gate := make(chan struct{})
	arrived := make(chan struct{}, 8)
	gone := make(chan struct{}, 8)
	files := http.FileServer(http.Dir(repoLibrary))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/packs/") {
			select {
			case arrived <- struct{}{}:
			default:
			}
			select {
			case <-gate:
			case <-r.Context().Done():
				gone <- struct{}{}
				return
			}
		}
		if missing != "" && strings.HasSuffix(r.URL.Path, "/"+missing) {
			http.NotFound(w, r)
			return
		}
		files.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	// Cleanup runs last registered first, so the gate opens before Close waits for the handlers.
	t.Cleanup(release)
	return openLibrary(t, srv.URL+"/index.yaml"), release, arrived, gone
}

// TestLibraryPanelFetchesARemotePack installs a pack from a library over http: while it is fetched the panel says so and its buttons are disabled, and once it arrives it is installed on the event loop.
func TestLibraryPanelFetchesARemotePack(t *testing.T) {
	dir := writeBareProject(t, "Bare")
	ed := newTestEditor(t)
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	lib, release, _, _ := remoteLibrary(t, "")
	if !lib.Remote() {
		t.Fatal("a library over http is not remote")
	}
	ed.Library = lib
	ed.SetLibraryPanelOpen(true)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))

	app.Press("id:library-install-dungeon-tiles")
	app.Settle()
	if got := ed.FetchingPack(); got != "dungeon-tiles" || !strings.Contains(ed.Status, "Fetching pack dungeon-tiles") {
		t.Fatalf("while fetching: FetchingPack %q, status %q", got, ed.Status)
	}
	if app.Enabled("id:library-install-dungeon-tiles") || app.Enabled("id:library-remove-dungeon-tiles") {
		t.Fatal("the panel's buttons are enabled while a pack is fetched")
	}
	if _, err := os.Stat(filepath.Join(dir, "packs")); !os.IsNotExist(err) {
		t.Fatalf("files were written before the pack arrived: %v", err)
	}

	release()
	app.WaitUntil(10*time.Second, func() bool { return ed.FetchingPack() == "" })
	if !strings.Contains(ed.Status, "Installed pack dungeon-tiles 1.0.0") {
		t.Fatalf("status = %q", ed.Status)
	}
	if _, err := os.Stat(filepath.Join(dir, "packs", "dungeon-tiles", "tiles.png")); err != nil {
		t.Fatal(err)
	}
	if !app.Enabled("id:library-remove-dungeon-tiles") {
		t.Fatal("Remove is disabled after the install")
	}
}

// TestLibraryPanelReportsAFailedFetch checks that a fetch that fails reports its error, installs nothing and leaves the panel usable.
func TestLibraryPanelReportsAFailedFetch(t *testing.T) {
	dir := writeBareProject(t, "Bare")
	ed := newTestEditor(t)
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	lib, release, _, _ := remoteLibrary(t, "tiles.png")
	release()
	ed.Library = lib
	ed.SetLibraryPanelOpen(true)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))

	app.Press("id:library-install-dungeon-tiles")
	app.WaitUntil(10*time.Second, func() bool { return ed.FetchingPack() == "" })
	if !strings.HasPrefix(ed.Status, "Error: ") || !strings.Contains(ed.Status, "404") {
		t.Fatalf("status = %q", ed.Status)
	}
	if _, err := os.Stat(filepath.Join(dir, "packs")); !os.IsNotExist(err) {
		t.Fatalf("a failed fetch wrote files: %v", err)
	}
	if ed.Project.Packs != nil || !app.Enabled("id:library-install-dungeon-tiles") {
		t.Fatalf("after a failed fetch: packs %+v, Install enabled %v", ed.Project.Packs, app.Enabled("id:library-install-dungeon-tiles"))
	}
}

// TestOpeningAProjectCancelsAFetch opens another project while a pack is fetched: the fetch is cancelled, nothing is installed into either project, and a new fetch for the newly opened project installs into it.
func TestOpeningAProjectCancelsAFetch(t *testing.T) {
	first := writeBareProject(t, "First")
	second := writeBareProject(t, "Second")
	ed := newTestEditor(t)
	if err := ed.OpenProject(first); err != nil {
		t.Fatal(err)
	}
	lib, release, inFlight, cancelled := remoteLibrary(t, "")
	ed.Library = lib
	ed.SetLibraryPanelOpen(true)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))

	app.Press("id:library-install-dungeon-tiles")
	app.Settle()
	if ed.FetchingPack() != "dungeon-tiles" {
		t.Fatalf("FetchingPack = %q", ed.FetchingPack())
	}
	// Wait until the pack request has reached the test server before cancelling; otherwise slow scheduling can cancel the context before the HTTP handler runs.
	select {
	case <-inFlight:
	case <-time.After(10 * time.Second):
		t.Fatal("the fetch request did not reach the test server")
	}
	if err := ed.OpenProject(second); err != nil {
		t.Fatal(err)
	}
	if ed.FetchingPack() != "" {
		t.Fatalf("after opening another project FetchingPack = %q", ed.FetchingPack())
	}
	select {
	case <-cancelled:
	case <-time.After(10 * time.Second):
		t.Fatal("the fetch was not cancelled")
	}
	app.Settle()
	if !app.Enabled("id:library-install-dungeon-tiles") {
		t.Fatal("Install is disabled after the fetch was cancelled")
	}

	release()
	app.Press("id:library-install-dungeon-tiles")
	app.WaitUntil(10*time.Second, func() bool { return ed.FetchingPack() == "" })
	if !strings.Contains(ed.Status, "Installed pack dungeon-tiles") {
		t.Fatalf("status = %q", ed.Status)
	}
	if _, err := os.Stat(filepath.Join(second, "packs", "dungeon-tiles", "tiles.png")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(first, "packs")); !os.IsNotExist(err) {
		t.Fatalf("the cancelled fetch installed into the first project: %v", err)
	}
}
