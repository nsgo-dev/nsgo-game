package editor_test

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/editor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func setupAssetsViewportClutterFixture(t *testing.T) *editor.Editor {
	t.Helper()
	dir := t.TempDir()
	mustWrite := func(rel, content string) {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("game.yaml", `version: 2
name: Clutter Test
id: dev.example.clutter
appVersion: 0.1.0
window:
  width: 640
  height: 360
autoload:
  mainScene: main
  scenes:
    - name: main
      path: scenes/main.scene.yaml
`)
	mustWrite("scenes/main.scene.yaml", `version: 2
name: Main
layers:
  - name: World
    objects:
      - id: crate_1
        name: Crate
        x: 0
        y: 0
        z: 0
`)
	imgPath := filepath.Join(dir, "art", "unused_icon.png")
	if err := os.MkdirAll(filepath.Dir(imgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for y := range 48 {
		for x := range 64 {
			img.Set(x, y, color.RGBA{R: 60, G: 120, B: 200, A: 255})
		}
	}
	f, err := os.Create(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ed.ProjectAssets = true
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	return ed
}

func TestAssetsMode3DViewportDeCluttersOverlaysAndRestoresInSceneMode(t *testing.T) {
	ed := setupAssetsViewportClutterFixture(t)
	ed.SetViewMode(editor.ViewMode3D)
	ed.SetOverlayLegendOpen(true)
	ed.SetShowRenderStats(true)
	ed.SetTool(editor.ToolPlace)
	ed.SetLeftRailMode(editor.LeftRailAssets)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900), nsgotest.Environment(core.Environment{
		OS:           core.OSMacOS,
		Idiom:        core.IdiomDesktop,
		Dark:         false,
		ReduceMotion: true,
	}))
	app.Settle()

	// Compact 3D preview in Assets mode keeps the top bar and orientation sphere,
	// while hiding 2D-only captions and heavy 3D editing chrome.
	if !app.Exists("id:view3d-bar") {
		t.Fatal("expected view3d-bar to stay visible in 3D Assets mode")
	}
	if !app.Exists("id:view3d-axes") {
		t.Fatal("expected view3d-axes to stay visible in 3D Assets mode")
	}
	for _, hiddenID := range []string{
		"assets-viewport-camera-label",
		"assets-viewport-drop-hint",
		"viewport-camera-caption",
		"view3d-help",
		"viewport-overlay-legend",
		"view3d-bottom-bar",
		"view3d-place-bar",
		"viewport3d-render-stats-panel",
		"view3d-orbit-left",
	} {
		if app.Exists("id:" + hiddenID) {
			t.Errorf("overlay %q should be hidden in compact 3D Assets mode", hiddenID)
		}
	}

	// Returning to Scene mode restores all 3D editing overlays.
	app.Post(func() { ed.SetLeftRailMode(editor.LeftRailScene) })
	app.Settle()

	for _, restoredID := range []string{
		"view3d-help",
		"viewport-overlay-legend",
		"view3d-bottom-bar",
		"view3d-place-bar",
		"viewport3d-render-stats-panel",
		"view3d-orbit-left",
	} {
		if !app.Exists("id:" + restoredID) {
			t.Errorf("overlay %q did not restore after returning to Scene mode", restoredID)
		}
	}
}

func TestAssetsMode2DCaptionsAndCardMetaDeduplication(t *testing.T) {
	ed := setupAssetsViewportClutterFixture(t)
	_ = ed.SetLanguage(editor.LanguageChinese)
	ed.SetViewMode(editor.ViewMode2D)
	ed.SetOverlayLegendOpen(true)
	ed.SetLeftRailMode(editor.LeftRailAssets)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900), nsgotest.Environment(core.Environment{
		OS:           core.OSMacOS,
		Idiom:        core.IdiomDesktop,
		Dark:         false,
		ReduceMotion: true,
	}))
	app.Settle()

	// 2D Assets mode shows the single Assets camera label and drop hint without duplicating viewport-camera-caption.
	if !app.Exists("id:assets-viewport-camera-label") {
		t.Fatal("expected assets-viewport-camera-label in 2D Assets mode")
	}
	if !app.Exists("id:assets-viewport-drop-hint") {
		t.Fatal("expected assets-viewport-drop-hint in 2D Assets mode")
	}
	hintBounds := app.Find("id:assets-viewport-drop-hint").Bounds()
	overlaysBounds := app.Find("id:viewport-overlays-button").Bounds()
	overlapHintOverlays := hintBounds.Origin.X < overlaysBounds.Origin.X+overlaysBounds.Size.Width &&
		hintBounds.Origin.X+hintBounds.Size.Width > overlaysBounds.Origin.X &&
		hintBounds.Origin.Y < overlaysBounds.Origin.Y+overlaysBounds.Size.Height &&
		hintBounds.Origin.Y+hintBounds.Size.Height > overlaysBounds.Origin.Y
	if overlapHintOverlays {
		t.Fatalf("assets-viewport-drop-hint %+v overlaps viewport-overlays-button %+v", hintBounds, overlaysBounds)
	}
	camBounds := app.Find("id:assets-viewport-camera-label").Bounds()
	overlapHintCam := hintBounds.Origin.X < camBounds.Origin.X+camBounds.Size.Width &&
		hintBounds.Origin.X+hintBounds.Size.Width > camBounds.Origin.X &&
		hintBounds.Origin.Y < camBounds.Origin.Y+camBounds.Size.Height &&
		hintBounds.Origin.Y+hintBounds.Size.Height > camBounds.Origin.Y
	if overlapHintCam {
		t.Fatalf("assets-viewport-drop-hint %+v overlaps assets-viewport-camera-label %+v", hintBounds, camBounds)
	}
	if app.Exists("id:viewport-camera-caption") {
		t.Fatal("viewport-camera-caption duplicated assets-viewport-camera-label in 2D Assets mode")
	}
	if app.Exists("id:viewport-overlay-legend") {
		t.Fatal("viewport-overlay-legend should be hidden in compact 2D Assets mode")
	}

	// Unused image card keeps its top-left badge and shows dimensions instead of repeating "未使用".
	card := app.Find("id:asset-card-art-unused-icon-png")
	if !strings.Contains(card.Props.Label, "64 × 48") {
		t.Fatalf("unused image card label = %q, want dimensions '64 × 48' instead of duplicated badge", card.Props.Label)
	}
	if strings.Contains(card.Props.Label, "未使用") {
		t.Fatalf("unused image card label %q should not duplicate badge text '未使用'", card.Props.Label)
	}

	// Chinese drop-zone hint should stay on a single crisp line (no orphan wrapped character).
	dropZone := app.Find("id:assets-drop-zone").Bounds()
	if dropZone.Size.Height > 44 {
		t.Fatalf("assets-drop-zone height = %.1f pt (> 44 pt), hint text wrapped unexpectedly", dropZone.Size.Height)
	}
}
