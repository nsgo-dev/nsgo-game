package editor_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/releaseplan"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestBuildReleaseScreenCaptureStoreMediaAndReadinessWarnings(t *testing.T) {
	dir := writeEditorProject(t)
	// Give the project a template default title and a two-shot capture plan with no rendered media yet.
	defaultTitleYAML := strings.Replace(projectYAML, "name: Demo", "name: Starter Game", 1) + `export:
  presets:
    - platform: web
`
	if err := os.WriteFile(filepath.Join(dir, project.FileName), []byte(defaultTitleYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenes", "title.scene.yaml"), []byte("version: 1\nname: Title\nvirtualWidth: 32\nvirtualHeight: 16\nbackgroundColor: '#112233'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenes", "play.scene.yaml"), []byte("version: 1\nname: Play\nvirtualWidth: 32\nvirtualHeight: 16\nbackgroundColor: '#224466'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "store"), 0o755); err != nil {
		t.Fatal(err)
	}
	planYAML := `version: 1
shots:
  - name: title
    scene: scenes/title.scene.yaml
    output: title
    sizes:
      - width: 32
        height: 16
  - name: play
    scene: scenes/play.scene.yaml
    frame: 4
    output: play
    sizes:
      - width: 32
        height: 16
`
	if err := os.WriteFile(filepath.Join(dir, "store", "capture.yaml"), []byte(planYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenBuildReleaseScreen(); err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))
	app.Settle()

	// Both default title and missing store media warnings appear in snapshot and rendered UI.
	snap := ed.BuildReleaseSnapshot()
	var sawTitle, sawMedia bool
	for _, w := range snap.StoreWarnings {
		if w.ID == releaseplan.ReadinessIDStoreTitle {
			sawTitle = true
		}
		if w.ID == releaseplan.ReadinessIDStoreMedia {
			sawMedia = true
		}
	}
	if !sawTitle || !sawMedia {
		t.Fatalf("StoreWarnings = %+v, want both store_title and store_media", snap.StoreWarnings)
	}
	if !app.Exists("id:build-release-store-warnings") {
		t.Fatal("build-release-store-warnings banner not rendered")
	}
	if !app.Exists("id:build-store-warning-store_title") {
		t.Fatal("default title warning row not rendered")
	}
	if !app.Exists("id:build-store-warning-store_media") {
		t.Fatal("missing store media warning row not rendered")
	}
	if !app.Exists("id:build-release-capture-media") {
		t.Fatal("Capture store media action button not rendered")
	}

	// Single-shot capture via CaptureStoreMedia("title") writes only the title image.
	var res storecapture.RunResult
	var capErr error
	app.Post(func() {
		res, capErr = ed.CaptureStoreMedia("title")
	})
	app.Settle()
	if capErr != nil {
		t.Fatalf("CaptureStoreMedia(title): %v", capErr)
	}
	if len(res.Images) != 1 || res.Images[0].Shot != "title" {
		t.Fatalf("CaptureStoreMedia(title) = %+v, want 1 image for title", res)
	}
	if _, err := os.Stat(filepath.Join(dir, "store", "media", "play-32x16.png")); !os.IsNotExist(err) {
		t.Fatalf("play image should not exist when only title shot was captured")
	}

	// Pressing "Capture store media" in the UI runs the shared storecapture.Run code path for the full plan.
	app.Press("id:build-release-capture-media")
	app.Settle()

	snap = ed.BuildReleaseSnapshot()
	for _, w := range snap.StoreWarnings {
		if w.ID == releaseplan.ReadinessIDStoreMedia {
			t.Fatalf("store_media warning persisted after Capture store media (status=%q): %+v", ed.Status, w)
		}
	}

	// Compare editor-rendered PNG bytes against calling storecapture.Run directly (same shared code path).
	directOut := filepath.Join(t.TempDir(), "cli-media")
	if _, err := storecapture.Run(context.Background(), storecapture.RunOptions{
		ProjectDir: dir,
		OutDir:     directOut,
	}); err != nil {
		t.Fatalf("storecapture.Run: %v", err)
	}
	for _, name := range []string{"title-32x16.png", "play-32x16.png"} {
		edBytes, err := os.ReadFile(filepath.Join(dir, "store", "media", name))
		if err != nil {
			t.Fatalf("read editor capture %s: %v", name, err)
		}
		cliBytes, err := os.ReadFile(filepath.Join(directOut, name))
		if err != nil {
			t.Fatalf("read CLI capture %s: %v", name, err)
		}
		if !bytes.Equal(edBytes, cliBytes) {
			t.Fatalf("%s differed between editor action and storecapture.Run", name)
		}
	}
}
