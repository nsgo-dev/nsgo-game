package editor_test

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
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
	ed.WaitAssetThumbnails()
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
	ed.WaitAssetThumbnails()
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
	if !(dropZone.Size.Height <= 44) {
		t.Fatalf("assets-drop-zone height = %.1f pt (> 44 pt), hint text wrapped unexpectedly", dropZone.Size.Height)
	}
}

func TestSceneAndAssetsSwitchShareIdenticalDockChromeGeometry(t *testing.T) {
	ed := setupAssetsViewportClutterFixture(t)
	_ = ed.SetLanguage(editor.LanguageChinese)
	ed.SetViewMode(editor.ViewMode3D)
	ed.SetLeftRailMode(editor.LeftRailScene)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900), nsgotest.Environment(core.Environment{
		OS:           core.OSMacOS,
		Idiom:        core.IdiomDesktop,
		Dark:         false,
		ReduceMotion: true,
	}))
	app.Settle()
	ed.WaitAssetThumbnails()
	app.Settle()

	sceneSwitch := app.Find("id:left-rail-switch").Bounds()
	sceneLeft := app.Find("id:editor-region-scene-tree").Bounds()
	sceneCenter := app.Find("id:editor-center-column").Bounds()
	sceneRight := app.Find("id:editor-region-inspector").Bounds()
	if !app.Exists("id:editor-dock-area") {
		t.Fatal("expected editor-dock-area in Scene mode")
	}

	app.Press("id:rail-mode-assets")
	app.Settle()

	if !app.Exists("id:editor-dock-area") {
		t.Fatal("expected editor-dock-area to stay mounted in Assets mode")
	}
	if !app.Exists("id:dock-tab-scene_tree") {
		t.Fatal("expected dock-tab-scene_tree to stay mounted in Assets mode")
	}
	assetsSwitch := app.Find("id:left-rail-switch").Bounds()
	assetsLeft := app.Find("id:editor-region-scene-tree").Bounds()
	assetsCenter := app.Find("id:editor-center-column").Bounds()
	assetsRight := app.Find("id:editor-region-inspector").Bounds()

	if assetsSwitch != sceneSwitch {
		t.Fatalf("left-rail-switch geometry jumped between Scene %+v and Assets %+v", sceneSwitch, assetsSwitch)
	}
	if assetsLeft != sceneLeft {
		t.Fatalf("editor-region-scene-tree bounds changed between Scene %+v and Assets %+v", sceneLeft, assetsLeft)
	}
	if assetsCenter != sceneCenter {
		t.Fatalf("editor-center-column bounds changed between Scene %+v and Assets %+v", sceneCenter, assetsCenter)
	}
	if assetsRight != sceneRight {
		t.Fatalf("editor-region-inspector bounds changed between Scene %+v and Assets %+v", sceneRight, assetsRight)
	}
}

func TestAssetsDrawerResizeHandleAndCollapse(t *testing.T) {
	ed := setupAssetsViewportClutterFixture(t)
	_ = ed.SetLanguage(editor.LanguageChinese)
	ed.SetViewMode(editor.ViewMode3D)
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
	ed.WaitAssetThumbnails()
	app.Settle()

	if !app.Exists("id:assets-drawer-resize-handle") {
		t.Fatal("expected assets-drawer-resize-handle in Assets mode")
	}
	if !app.Exists("id:asset-drawer-collapse") {
		t.Fatal("expected asset-drawer-collapse button in Assets mode")
	}

	initialVP := app.Find("id:editor-region-viewport").Bounds().Size.Height
	initialDrawer := app.Find("id:asset-drawer").Bounds().Size.Height
	if initialVP != 250 {
		t.Fatalf("initial viewport height = %.1f, want 250", initialVP)
	}

	// 1. Drag resize handle down by +80 pt: viewport grows, drawer shrinks.
	app.Pan("id:assets-drawer-resize-handle", core.Point{Y: 40}, core.Point{Y: 80})
	app.Settle()

	grownVP := app.Find("id:editor-region-viewport").Bounds().Size.Height
	shrunkDrawer := app.Find("id:asset-drawer").Bounds().Size.Height
	if !(grownVP >= initialVP+60) {
		t.Fatalf("viewport height after dragging down = %.1f, want >= %.1f", grownVP, initialVP+60)
	}
	if !(shrunkDrawer < initialDrawer) {
		t.Fatalf("drawer height after dragging down = %.1f, want < %.1f", shrunkDrawer, initialDrawer)
	}

	// 2. Drag resize handle all the way up: viewport snaps shut (0 pt) and drawer fills the center pane.
	app.Pan("id:assets-drawer-resize-handle", core.Point{Y: -160}, core.Point{Y: -320})
	app.Settle()

	if got := ed.AssetsViewportHeight(); got != 0 {
		t.Fatalf("AssetsViewportHeight after dragging up past collapse threshold = %.1f, want 0", got)
	}
	if fullDrawer := app.Find("id:asset-drawer").Bounds().Size.Height; !(fullDrawer > initialDrawer+200) {
		t.Fatalf("asset-drawer height when viewport hidden = %.1f, want > %.1f", fullDrawer, initialDrawer+200)
	}

	// 3. Dragging back down from 0 pt reopens the viewport preview.
	app.Pan("id:assets-drawer-resize-handle", core.Point{Y: 90}, core.Point{Y: 180})
	app.Settle()

	if got := ed.AssetsViewportHeight(); !(got >= 110) {
		t.Fatalf("AssetsViewportHeight after dragging back down = %.1f, want >= 110", got)
	}

	// 4. Press collapse button: Asset Drawer collapses to 44 pt header, cards hide, viewport expands.
	app.Press("id:asset-drawer-collapse")
	app.Settle()

	if !ed.AssetDrawerCollapsed() {
		t.Fatal("expected AssetDrawerCollapsed() == true after pressing collapse button")
	}
	if dh := app.Find("id:asset-drawer").Bounds().Size.Height; !(dh <= 46) {
		t.Fatalf("collapsed asset-drawer height = %.1f, want <= 46", dh)
	}
	if app.Exists("id:asset-card-art-unused-icon-png") {
		t.Fatal("asset cards should be hidden while asset-drawer is collapsed")
	}
	if vh := app.Find("id:editor-region-viewport").Bounds().Size.Height; !(vh > grownVP) {
		t.Fatalf("viewport height when drawer collapsed = %.1f, want > %.1f", vh, grownVP)
	}

	// 5. Press collapse button again: Asset Drawer expands and cards return.
	app.Press("id:asset-drawer-collapse")
	app.Settle()

	if ed.AssetDrawerCollapsed() {
		t.Fatal("expected AssetDrawerCollapsed() == false after pressing expand button")
	}
	if !app.Exists("id:asset-card-art-unused-icon-png") {
		t.Fatal("asset cards did not reappear after expanding asset-drawer")
	}
}

func TestProblemsPanelCollapseAndReopenFromStatusBar(t *testing.T) {
	ed := setupAssetsViewportClutterFixture(t)
	_ = ed.SetLanguage(editor.LanguageChinese)
	ed.SetViewMode(editor.ViewMode3D)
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
	ed.WaitAssetThumbnails()
	app.Settle()

	if !app.Exists("id:problems-panel") || !app.Exists("id:problems-collapse") {
		t.Fatal("expected problems-panel and problems-collapse button on initial open")
	}
	drawerBefore := app.Find("id:asset-drawer").Bounds().Size.Height

	// 1. Click collapse button on Problems panel: hides bottom Problems panel and frees height for workspace.
	app.Press("id:problems-collapse")
	app.Settle()

	if ed.PanelVisible(editor.PanelProblems) {
		t.Fatal("PanelProblems remained visible after pressing problems-collapse")
	}
	if app.Exists("id:problems-panel") {
		t.Fatal("problems-panel remained mounted after pressing problems-collapse")
	}
	if drawerAfter := app.Find("id:asset-drawer").Bounds().Size.Height; !(drawerAfter > drawerBefore+80) {
		t.Fatalf("asset-drawer height after collapsing Problems = %.1f, want > %.1f", drawerAfter, drawerBefore+80)
	}

	// 2. Click status-problems-pill in the bottom status bar: restores Problems panel cleanly.
	app.Press("id:status-problems-pill")
	app.Settle()

	if !ed.PanelVisible(editor.PanelProblems) || !app.Exists("id:problems-panel") {
		t.Fatal("status-problems-pill did not restore collapsed Problems panel")
	}
}
