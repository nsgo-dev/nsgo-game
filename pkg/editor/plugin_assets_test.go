package editor_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func setupPluginAssetProject(t *testing.T, pluginsYAML string) string {
	t.Helper()
	dir := t.TempDir()
	gameYAML := "version: 1\nname: PluginAssets\nid: com.example.pluginassets\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\nautoload:\n  mainScene: main\n  scenes:\n    - name: main\n      path: scenes/main.scene.yaml\n"
	if pluginsYAML != "" {
		gameYAML += "editor:\n  plugins: [" + pluginsYAML + "]\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte(gameYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	sceneYAML := "version: 1\nlayers:\n  - name: main\n"
	if err := os.WriteFile(filepath.Join(dir, "scenes", "main.scene.yaml"), []byte(sceneYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "art"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "art", "hero.skel.json"), []byte(`{"bones":["root","arm"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func makeSkelPlugin(drawHandled *bool, imported *[]editor.ImportInput) editor.Plugin {
	return editor.Plugin{
		Name: "skelkit",
		API:  gameplugin.APIVersion,
		Importers: []editor.AssetImporter{{
			ID:         "skeleton",
			Extensions: []string{".skel.json"},
			Label:      "Skeleton",
			Settings: []sceneformat.Field{
				{Name: "scale", Kind: sceneformat.FieldFloat, Default: 1.0, Min: sceneformat.Float64(0.1), Max: sceneformat.Float64(10.0), Step: 0.1, Doc: "Skeleton scale"},
				{Name: "premultiplied", Kind: sceneformat.FieldBool, Default: false, Doc: "Premultiplied alpha"},
				{Name: "mode", Kind: sceneformat.FieldString, Default: "baked", Enum: []string{"baked", "runtime"}, Doc: "Export mode"},
			},
			Import: func(ctx context.Context, in editor.ImportInput) (editor.ImportResult, error) {
				if imported != nil {
					*imported = append(*imported, in)
				}
				outRel := strings.TrimSuffix(in.Path, ".skel.json") + ".rig.yaml"
				if err := in.Root.WriteFile(outRel, []byte("version: 1\nbones: 2\n"), 0o644); err != nil {
					return editor.ImportResult{}, err
				}
				return editor.ImportResult{Outputs: []string{outRel}}, nil
			},
		}},
		Previews: []editor.AssetPreview{{
			Extensions: []string{".skel.json"},
			Draw: func(ed *editor.Editor, d *core.Drawing, relPath string, w, h float32) bool {
				if drawHandled != nil && !*drawHandled {
					return false
				}
				d.SetFillColor(core.RGBA(0x38BDF8, 1)).FillRect(4, 4, w-8, h-8)
				return true
			},
		}},
	}
}

func TestRegisterPluginValidatesImportersAndPreviews(t *testing.T) {
	noopImport := func(context.Context, editor.ImportInput) (editor.ImportResult, error) {
		return editor.ImportResult{}, nil
	}
	noopDraw := func(*editor.Editor, *core.Drawing, string, float32, float32) bool { return true }

	cases := []struct {
		name string
		p    editor.Plugin
		want string
	}{
		{"importer no ID", editor.Plugin{Name: "p", API: gameplugin.APIVersion, Importers: []editor.AssetImporter{{Extensions: []string{".ink"}, Label: "Ink", Import: noopImport}}}, "no ID"},
		{"importer dot in ID", editor.Plugin{Name: "p", API: gameplugin.APIVersion, Importers: []editor.AssetImporter{{ID: "a.b", Extensions: []string{".ink"}, Label: "Ink", Import: noopImport}}}, "must not contain '.'"},
		{"importer slash in ID", editor.Plugin{Name: "p", API: gameplugin.APIVersion, Importers: []editor.AssetImporter{{ID: "a/b", Extensions: []string{".ink"}, Label: "Ink", Import: noopImport}}}, "path separators"},
		{"importer invalid plugin name with slash", editor.Plugin{Name: "p/x", API: gameplugin.APIVersion, Importers: []editor.AssetImporter{{ID: "ink", Extensions: []string{".ink"}, Label: "Ink", Import: noopImport}}}, "not a valid"},
		{"importer no label", editor.Plugin{Name: "p", API: gameplugin.APIVersion, Importers: []editor.AssetImporter{{ID: "ink", Extensions: []string{".ink"}, Import: noopImport}}}, "no label"},
		{"importer no ext", editor.Plugin{Name: "p", API: gameplugin.APIVersion, Importers: []editor.AssetImporter{{ID: "ink", Label: "Ink", Import: noopImport}}}, "at least one extension"},
		{"importer uppercase ext", editor.Plugin{Name: "p", API: gameplugin.APIVersion, Importers: []editor.AssetImporter{{ID: "ink", Extensions: []string{".INK"}, Label: "Ink", Import: noopImport}}}, "lower-case"},
		{"importer geometry setting", editor.Plugin{Name: "p", API: gameplugin.APIVersion, Importers: []editor.AssetImporter{{ID: "ink", Extensions: []string{".ink"}, Label: "Ink", Settings: []sceneformat.Field{{Name: "origin", Kind: sceneformat.FieldPoint}}, Import: noopImport}}}, "support only bool"},
		{"importer built-in ext", editor.Plugin{Name: "p", API: gameplugin.APIVersion, Importers: []editor.AssetImporter{{ID: "ink", Extensions: []string{".hero.png"}, Label: "Ink", Import: noopImport}}}, "built-in"},
		{"importer reserved ext", editor.Plugin{Name: "p", API: gameplugin.APIVersion, Importers: []editor.AssetImporter{{ID: "ink", Extensions: []string{".import.yaml"}, Label: "Ink", Import: noopImport}}}, "reserved"},
		{"importer no func", editor.Plugin{Name: "p", API: gameplugin.APIVersion, Importers: []editor.AssetImporter{{ID: "ink", Extensions: []string{".ink"}, Label: "Ink"}}}, "no Import function"},
		{"importer dup ID", editor.Plugin{Name: "p", API: gameplugin.APIVersion, Importers: []editor.AssetImporter{
			{ID: "ink", Extensions: []string{".ink"}, Label: "Ink", Import: noopImport},
			{ID: "ink", Extensions: []string{".ink2"}, Label: "Ink2", Import: noopImport},
		}}, "two importers"},
		{"importer dup ext", editor.Plugin{Name: "p", API: gameplugin.APIVersion, Importers: []editor.AssetImporter{
			{ID: "a", Extensions: []string{".ink"}, Label: "A", Import: noopImport},
			{ID: "b", Extensions: []string{".ink"}, Label: "B", Import: noopImport},
		}}, "claimed by both"},
		{"importer invalid setting", editor.Plugin{Name: "p", API: gameplugin.APIVersion, Importers: []editor.AssetImporter{
			{ID: "ink", Extensions: []string{".ink"}, Label: "Ink", Settings: []sceneformat.Field{{Name: "bad", Kind: sceneformat.FieldBool, Min: sceneformat.Float64(0)}}, Import: noopImport},
		}}, "cannot have a range"},
		{"preview no ext", editor.Plugin{Name: "p", API: gameplugin.APIVersion, Previews: []editor.AssetPreview{{Draw: noopDraw}}}, "at least one extension"},
		{"preview no draw", editor.Plugin{Name: "p", API: gameplugin.APIVersion, Previews: []editor.AssetPreview{{Extensions: []string{".ink"}}}}, "no Draw function"},
		{"preview dup ext", editor.Plugin{Name: "p", API: gameplugin.APIVersion, Previews: []editor.AssetPreview{
			{Extensions: []string{".ink"}, Draw: noopDraw},
			{Extensions: []string{".ink"}, Draw: noopDraw},
		}}, "claimed by both"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ed, err := editor.New(nil, sceneformat.AtlasMap{})
			if err != nil {
				t.Fatal(err)
			}
			if err := ed.RegisterPlugin(tc.p); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("RegisterPlugin = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestPluginImporterAndPreviewEnableDisableAndFallback(t *testing.T) {
	dir := setupPluginAssetProject(t, "")
	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	drawHandled := true
	var imported []editor.ImportInput
	if err := ed.RegisterPlugin(makeSkelPlugin(&drawHandled, &imported)); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}

	// Plugin is registered but OFF: importer, drawer, and preview must be inactive.
	if kind := ed.AssetImportKind("art/hero.skel.json"); kind != editor.AssetImportNone {
		t.Fatalf("AssetImportKind while off = %q, want empty", kind)
	}
	if _, _, ok := ed.AssetImporterFor("art/hero.skel.json"); ok {
		t.Fatal("AssetImporterFor returned true while plugin is off")
	}
	if ed.DrawAssetPreview(&core.Drawing{}, "art/hero.skel.json", 64, 64) {
		t.Fatal("DrawAssetPreview returned true while plugin is off")
	}
	snapOff := ed.AssetDrawerSnapshot()
	for _, it := range snapOff.AllItems {
		if it.Path == "art/hero.skel.json" {
			t.Fatal("plugin asset appeared in drawer while plugin is off")
		}
	}

	// Turn plugin ON: importer, drawer classification, and preview become active.
	if err := ed.SetPluginEnabled("skelkit", true); err != nil {
		t.Fatalf("SetPluginEnabled(true): %v", err)
	}
	if kind := ed.AssetImportKind("art/hero.skel.json"); kind != editor.AssetImportPlugin {
		t.Fatalf("AssetImportKind while on = %q, want %q", kind, editor.AssetImportPlugin)
	}
	snapOn := ed.AssetDrawerSnapshot()
	var found *editor.AssetDrawerItem
	for i := range snapOn.AllItems {
		if snapOn.AllItems[i].Path == "art/hero.skel.json" {
			found = &snapOn.AllItems[i]
			break
		}
	}
	if found == nil || found.KindLabel != "Skeleton" {
		t.Fatalf("drawer item = %+v, want KindLabel=Skeleton", found)
	}

	// Preview draws when Draw returns true, and falls back when Draw returns false.
	d := &core.Drawing{}
	if !ed.DrawAssetPreview(d, "art/hero.skel.json", 64, 64) || len(d.Ops) == 0 {
		t.Fatalf("DrawAssetPreview did not paint custom preview (ops=%d)", len(d.Ops))
	}
	drawHandled = false
	d2 := &core.Drawing{}
	if ed.DrawAssetPreview(d2, "art/hero.skel.json", 64, 64) {
		t.Fatal("DrawAssetPreview returned true when Draw returned false")
	}

	// Run importer with defaults and verify output written inside project root.
	res, err := ed.RunAssetImporter(context.Background(), "art/hero.skel.json")
	if err != nil {
		t.Fatalf("RunAssetImporter: %v", err)
	}
	if !reflect.DeepEqual(res.Outputs, []string{"art/hero.rig.yaml"}) {
		t.Fatalf("Outputs = %v, want [art/hero.rig.yaml]", res.Outputs)
	}
	if len(imported) != 1 || imported[0].Settings["scale"] != 1.0 || imported[0].Settings["premultiplied"] != false || imported[0].Settings["mode"] != "baked" {
		t.Fatalf("ImportInput settings = %+v", imported)
	}

	// Turn plugin OFF again: importer and preview deactivate immediately.
	if err := ed.SetPluginEnabled("skelkit", false); err != nil {
		t.Fatalf("SetPluginEnabled(false): %v", err)
	}
	if kind := ed.AssetImportKind("art/hero.skel.json"); kind != editor.AssetImportNone {
		t.Fatalf("AssetImportKind after disable = %q, want empty", kind)
	}
}

func TestPluginExtensionConflictsReportedAtEnableTime(t *testing.T) {
	noopImport := func(context.Context, editor.ImportInput) (editor.ImportResult, error) {
		return editor.ImportResult{}, nil
	}
	noopDraw := func(*editor.Editor, *core.Drawing, string, float32, float32) bool { return true }

	dir := setupPluginAssetProject(t, "pluga, plugb, preva, prevb")
	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	var bEnabled bool
	for _, p := range []editor.Plugin{
		{
			Name: "pluga",
			API:  gameplugin.APIVersion,
			Importers: []editor.AssetImporter{{
				ID: "skel", Extensions: []string{".skel.json"}, Label: "SkelA", Import: noopImport,
			}},
		},
		{
			Name: "plugb",
			API:  gameplugin.APIVersion,
			Importers: []editor.AssetImporter{{
				ID: "skel", Extensions: []string{".skel.json"}, Label: "SkelB", Import: noopImport,
			}},
			OnEnable: func(*editor.Editor) error {
				bEnabled = true
				return nil
			},
		},
		{
			Name:     "preva",
			API:      gameplugin.APIVersion,
			Previews: []editor.AssetPreview{{Extensions: []string{".skel.json"}, Draw: noopDraw}},
		},
		{
			Name:     "prevb",
			API:      gameplugin.APIVersion,
			Previews: []editor.AssetPreview{{Extensions: []string{".skel.json"}, Draw: noopDraw}},
		},
	} {
		if err := ed.RegisterPlugin(p); err != nil {
			t.Fatal(err)
		}
	}

	if err := ed.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	// pluga and preva coexist (importer vs preview) and stay enabled; plugb and prevb fail with extension conflict.
	if !ed.PluginEnabled("pluga") || !ed.PluginEnabled("preva") {
		t.Fatalf("expected pluga and preva enabled; ActivePlugins = %v", ed.ActivePlugins())
	}
	if ed.PluginEnabled("plugb") || ed.PluginEnabled("prevb") {
		t.Fatalf("conflicting plugins should stay disabled; ActivePlugins = %v", ed.ActivePlugins())
	}
	if bEnabled {
		t.Fatal("OnEnable must not run for a plugin rejected by an extension conflict")
	}

	probs := ed.PluginProblems()
	if len(probs) != 2 {
		t.Fatalf("PluginProblems = %+v, want 2 conflicts", probs)
	}
	if probs[0].Name != "plugb" || probs[0].Kind != editor.PluginProblemExtensionConflict || probs[0].ConflictExtension != ".skel.json" || probs[0].ConflictWith != "pluga" {
		t.Fatalf("probs[0] = %+v", probs[0])
	}
	if probs[1].Name != "prevb" || probs[1].Kind != editor.PluginProblemExtensionConflict || probs[1].ConflictExtension != ".skel.json" || probs[1].ConflictWith != "preva" {
		t.Fatalf("probs[1] = %+v", probs[1])
	}
	if !strings.Contains(ed.Status, ".skel.json") {
		t.Fatalf("Status = %q, want extension conflict message", ed.Status)
	}

	// Turning off pluga resolves plugb's conflict and enables plugb.
	if err := ed.SetPluginEnabled("pluga", false); err != nil {
		t.Fatalf("SetPluginEnabled(pluga, false): %v", err)
	}
	if !ed.PluginEnabled("plugb") || !bEnabled {
		t.Fatalf("plugb should enable once pluga turns off; ActivePlugins = %v", ed.ActivePlugins())
	}
}

func TestPluginImportOutputConfinementAndTextMediaRule(t *testing.T) {
	cases := []struct {
		name  string
		write func(t *testing.T, in editor.ImportInput) (editor.ImportResult, error)
		want  string
	}{
		{
			name: "escape with dotdot",
			write: func(t *testing.T, in editor.ImportInput) (editor.ImportResult, error) {
				return editor.ImportResult{Outputs: []string{"../outside.yaml"}}, nil
			},
			want: "escapes the project root",
		},
		{
			name: "disallowed gob output",
			write: func(t *testing.T, in editor.ImportInput) (editor.ImportResult, error) {
				if err := in.Root.WriteFile("art/hero.gob", []byte("text"), 0o644); err != nil {
					return editor.ImportResult{}, err
				}
				return editor.ImportResult{Outputs: []string{"art/hero.gob"}}, nil
			},
			want: "disallowed binary extension",
		},
		{
			name: "binary bytes in custom extension",
			write: func(t *testing.T, in editor.ImportInput) (editor.ImportResult, error) {
				if err := in.Root.WriteFile("art/hero.skelbin", []byte{0x00, 0xff, 0x01}, 0o644); err != nil {
					return editor.ImportResult{}, err
				}
				return editor.ImportResult{Outputs: []string{"art/hero.skelbin"}}, nil
			},
			want: "is binary",
		},
		{
			name: "overwrite sidecar refused",
			write: func(t *testing.T, in editor.ImportInput) (editor.ImportResult, error) {
				return editor.ImportResult{Outputs: []string{"art/hero.skel.json.import.yaml"}}, nil
			},
			want: "sidecar",
		},
		{
			name: "overwrite source sidecar refused",
			write: func(t *testing.T, in editor.ImportInput) (editor.ImportResult, error) {
				return editor.ImportResult{Outputs: []string{"art/hero.skel.json.source.yaml"}}, nil
			},
			want: "sidecar",
		},
		{
			name: "symlink output inside project refused",
			write: func(t *testing.T, in editor.ImportInput) (editor.ImportResult, error) {
				if err := in.Root.WriteFile("art/real.yaml", []byte("version: 1\n"), 0o644); err != nil {
					return editor.ImportResult{}, err
				}
				if err := os.Symlink(filepath.Join(in.ProjectRoot, "art", "real.yaml"), filepath.Join(in.ProjectRoot, "art", "link.yaml")); err != nil {
					t.Skipf("symlink unsupported: %v", err)
				}
				return editor.ImportResult{Outputs: []string{"art/link.yaml"}}, nil
			},
			want: "symlink",
		},
		{
			name: "symlink parent directory refused",
			write: func(t *testing.T, in editor.ImportInput) (editor.ImportResult, error) {
				if err := os.MkdirAll(filepath.Join(in.ProjectRoot, "art", "target"), 0o755); err != nil {
					return editor.ImportResult{}, err
				}
				if err := in.Root.WriteFile("art/target/out.yaml", []byte("version: 1\n"), 0o644); err != nil {
					return editor.ImportResult{}, err
				}
				if err := os.Symlink(filepath.Join(in.ProjectRoot, "art", "target"), filepath.Join(in.ProjectRoot, "art", "dirlink")); err != nil {
					t.Skipf("symlink unsupported: %v", err)
				}
				return editor.ImportResult{Outputs: []string{"art/dirlink/out.yaml"}}, nil
			},
			want: "symlink",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := setupPluginAssetProject(t, "badkit")
			ed, err := editor.New(nil, sceneformat.AtlasMap{})
			if err != nil {
				t.Fatal(err)
			}
			if err := ed.RegisterPlugin(editor.Plugin{
				Name: "badkit",
				API:  gameplugin.APIVersion,
				Importers: []editor.AssetImporter{{
					ID: "bad", Extensions: []string{".skel.json"}, Label: "Bad",
					Import: func(ctx context.Context, in editor.ImportInput) (editor.ImportResult, error) {
						return tc.write(t, in)
					},
				}},
			}); err != nil {
				t.Fatal(err)
			}
			if err := ed.OpenProject(dir); err != nil {
				t.Fatal(err)
			}
			if _, err := ed.RunAssetImporter(context.Background(), "art/hero.skel.json"); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("RunAssetImporter = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestPluginImportInspectorSettingsValidationAndMissingPluginPreservation(t *testing.T) {
	dir := setupPluginAssetProject(t, "skelkit")
	// Also place a built-in PNG to verify version 1 sidecars remain unchanged.
	writeSolidPNG(t, filepath.Join(dir, "art", "sprite.png"), 4, 4)

	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.RegisterPlugin(makeSkelPlugin(nil, nil)); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}

	// Built-in PNG edit stays version 1 byte-for-byte.
	if err := ed.SetImageImportFilter("art/sprite.png", "nearest"); err != nil {
		t.Fatalf("SetImageImportFilter: %v", err)
	}
	pngSidecar, err := os.ReadFile(filepath.Join(dir, "art", "sprite.png.import.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	wantV1 := importsettings.SchemaComment + "\nversion: 1\nimage:\n  filter: nearest\n"
	if string(pngSidecar) != wantV1 {
		t.Fatalf("built-in PNG sidecar =\n%s\nwant\n%s", pngSidecar, wantV1)
	}

	// Select plugin asset and inspect its UI with plugin enabled.
	ed.SelectFile("art/hero.skel.json")
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 800))

	if !app.Exists("id:inspector-asset-import") {
		t.Fatal("asset import inspector did not appear for plugin asset")
	}
	if !app.Exists("id:import-plugin-field-scale") || !app.Exists("id:import-plugin-field-premultiplied") || !app.Exists("id:import-plugin-field-mode") {
		t.Fatal("expected typed plugin setting controls in import inspector")
	}

	// Range validation rejects out-of-bounds value.
	if err := ed.SetPluginImportSetting("art/hero.skel.json", "scale", 99.0); err == nil {
		t.Fatal("SetPluginImportSetting accepted out-of-range scale 99.0")
	}
	// Valid edits write version 2 sidecar with plugin section.
	if err := ed.SetPluginImportSetting("art/hero.skel.json", "scale", 0.5); err != nil {
		t.Fatalf("SetPluginImportSetting scale: %v", err)
	}
	if err := ed.SetPluginImportSetting("art/hero.skel.json", "premultiplied", true); err != nil {
		t.Fatalf("SetPluginImportSetting premultiplied: %v", err)
	}
	app.Settle()

	sidecarPath := filepath.Join(dir, "art", "hero.skel.json.import.yaml")
	rawV2, err := os.ReadFile(sidecarPath)
	if err != nil {
		t.Fatal(err)
	}
	wantV2 := importsettings.SchemaCommentV2 + "\nversion: 2\nplugin:\n  importer: skelkit.skeleton\n  settings:\n    premultiplied: true\n    scale: 0.5\n"
	if string(rawV2) != wantV2 {
		t.Fatalf("plugin sidecar =\n%s\nwant\n%s", rawV2, wantV2)
	}

	// Reimport via ReimportAsset runs the plugin importer and writes art/hero.rig.yaml.
	if err := ed.ReimportAsset("art/hero.skel.json"); err != nil {
		t.Fatalf("ReimportAsset: %v", err)
	}
	app.WaitUntil(5*time.Second, func() bool { return !ed.AssetsBuilding() })
	if err := ed.AssetsBuildLastError(); err != nil {
		t.Fatalf("plugin reimport: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "art", "hero.rig.yaml")); err != nil {
		t.Fatalf("expected art/hero.rig.yaml output: %v", err)
	}

	// Now open the same project in a fresh editor WITHOUT skelkit registered (missing plugin).
	edMissing, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	if err := edMissing.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if kind := edMissing.AssetImportKind("art/hero.skel.json"); kind != editor.AssetImportPlugin {
		t.Fatalf("AssetImportKind with missing plugin = %q, want %q", kind, editor.AssetImportPlugin)
	}
	info, err := edMissing.InspectAssetImport("art/hero.skel.json")
	if err != nil {
		t.Fatalf("InspectAssetImport with missing plugin: %v", err)
	}
	if !info.PluginMissing || info.PluginName != "skelkit" || info.PluginImporter != "skelkit.skeleton" {
		t.Fatalf("InspectAssetImport missing info = %+v", info)
	}
	// Editing plugin settings is refused while plugin is missing.
	if err := edMissing.SetPluginImportSetting("art/hero.skel.json", "scale", 2.0); err == nil {
		t.Fatal("SetPluginImportSetting succeeded while plugin is missing")
	}
	// Editing credit preserves the plugin section verbatim!
	if err := edMissing.SetAssetImportCredit("art/hero.skel.json", &importsettings.Credit{Author: "Ana", License: "CC0-1.0"}); err != nil {
		t.Fatalf("SetAssetImportCredit with missing plugin: %v", err)
	}
	afterCredit, err := os.ReadFile(sidecarPath)
	if err != nil {
		t.Fatal(err)
	}
	parsedAfter, err := importsettings.Parse(afterCredit)
	if err != nil {
		t.Fatalf("Parse after credit edit: %v", err)
	}
	if parsedAfter.Version != 2 || parsedAfter.Plugin == nil || parsedAfter.Plugin.Importer != "skelkit.skeleton" || parsedAfter.Plugin.Settings["scale"] != 0.5 || parsedAfter.Plugin.Settings["premultiplied"] != true {
		t.Fatalf("plugin section not preserved verbatim: %+v", parsedAfter)
	}

	// Mount inspector with missing plugin and verify warning banner + disabled Reimport.
	edMissing.SelectFile("art/hero.skel.json")
	appMissing := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, edMissing)
	}, nsgotest.Size(1280, 800))
	if !appMissing.Exists("id:import-plugin-missing") {
		t.Fatal("missing-plugin warning banner did not appear in import inspector")
	}
	if !appMissing.Find("id:import-reimport").Props.Disabled {
		t.Fatal("Reimport button should be disabled when required plugin is missing")
	}
	if !appMissing.Exists("id:import-plugin-preserved-scale") {
		t.Fatal("preserved plugin setting should be shown read-only when plugin is missing")
	}
}

func TestPluginImporterMultiDotPrecedenceResetUndoAndForeignSidecarGuard(t *testing.T) {
	dir := setupPluginAssetProject(t, "generic, specialized")
	if err := os.WriteFile(filepath.Join(dir, "art", "ward.ward.csv"), []byte("id,hp\np1,3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "art", "plain.csv"), []byte("a,b\n1,2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	noopImport := func(context.Context, editor.ImportInput) (editor.ImportResult, error) {
		return editor.ImportResult{}, nil
	}

	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "generic",
		API:  gameplugin.APIVersion,
		Importers: []editor.AssetImporter{{
			ID: "csv", Extensions: []string{".csv"}, Label: "CSV",
			Settings: []sceneformat.Field{{Name: "header", Kind: sceneformat.FieldBool, Default: true}},
			Import:   noopImport,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "specialized",
		API:  gameplugin.APIVersion,
		Importers: []editor.AssetImporter{{
			ID: "ward", Extensions: []string{".ward.csv"}, Label: "Ward Roster",
			Settings: []sceneformat.Field{{Name: "defaultMax", Kind: sceneformat.FieldInt, Default: 5, Min: sceneformat.Float64(1), Max: sceneformat.Float64(20)}},
			Import:   noopImport,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}

	// Longest multi-dot suffix (.ward.csv) must beat shorter .csv even when generic is listed first.
	if plug, imp, ok := ed.AssetImporterFor("art/ward.ward.csv"); !ok || plug != "specialized" || imp.ID != "ward" {
		t.Fatalf("AssetImporterFor(.ward.csv) = (%q, %q, %v), want (specialized, ward, true)", plug, imp.ID, ok)
	}
	if plug, imp, ok := ed.AssetImporterFor("art/plain.csv"); !ok || plug != "generic" || imp.ID != "csv" {
		t.Fatalf("AssetImporterFor(.csv) = (%q, %q, %v), want (generic, csv, true)", plug, imp.ID, ok)
	}

	// Set, Reset, Undo, and Redo on typed plugin setting.
	if err := ed.SetPluginImportSetting("art/ward.ward.csv", "defaultMax", 12); err != nil {
		t.Fatalf("SetPluginImportSetting: %v", err)
	}
	info, err := ed.InspectAssetImport("art/ward.ward.csv")
	if err != nil {
		t.Fatal(err)
	}
	if v, ov := info.EffectivePluginSetting("defaultMax"); !ov || v != 12 {
		t.Fatalf("EffectivePluginSetting after set = (%v, %v), want (12, true)", v, ov)
	}
	if err := ed.ResetPluginImportSetting("art/ward.ward.csv", "defaultMax"); err != nil {
		t.Fatalf("ResetPluginImportSetting: %v", err)
	}
	info, err = ed.InspectAssetImport("art/ward.ward.csv")
	if err != nil {
		t.Fatal(err)
	}
	if v, ov := info.EffectivePluginSetting("defaultMax"); ov || v != 5 {
		t.Fatalf("EffectivePluginSetting after reset = (%v, %v), want (5, false)", v, ov)
	}
	if !ed.History.Undo() {
		t.Fatal("Undo after ResetPluginImportSetting returned false")
	}
	info, err = ed.InspectAssetImport("art/ward.ward.csv")
	if err != nil {
		t.Fatal(err)
	}
	if v, ov := info.EffectivePluginSetting("defaultMax"); !ov || v != 12 {
		t.Fatalf("EffectivePluginSetting after Undo = (%v, %v), want (12, true)", v, ov)
	}

	// Sidecar naming a different importer must not be mutated by Set or Reset.
	foreignSidecar := filepath.Join(dir, "art", "plain.csv.import.yaml")
	foreignContent := importsettings.SchemaCommentV2 + "\nversion: 2\nplugin:\n  importer: other.csv\n  settings:\n    header: false\n"
	if err := os.WriteFile(foreignSidecar, []byte(foreignContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetPluginImportSetting("art/plain.csv", "header", true); err == nil || !strings.Contains(err.Error(), "other.csv") {
		t.Fatalf("SetPluginImportSetting on foreign sidecar = %v, want mismatch error", err)
	}
	if err := ed.ResetPluginImportSetting("art/plain.csv", "header"); err == nil || !strings.Contains(err.Error(), "other.csv") {
		t.Fatalf("ResetPluginImportSetting on foreign sidecar = %v, want mismatch error", err)
	}
	gotForeign, err := os.ReadFile(foreignSidecar)
	if err != nil || string(gotForeign) != foreignContent {
		t.Fatalf("foreign sidecar modified:\n%s\nwant\n%s", gotForeign, foreignContent)
	}
}

func TestPluginReimportRunsOffUIGoroutineAndCancels(t *testing.T) {
	dir := setupPluginAssetProject(t, "slowkit")
	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "slowkit",
		API:  gameplugin.APIVersion,
		Importers: []editor.AssetImporter{{
			ID: "skeleton", Extensions: []string{".skel.json"}, Label: "Skeleton",
			Import: func(ctx context.Context, in editor.ImportInput) (editor.ImportResult, error) {
				close(started)
				<-ctx.Done()
				return editor.ImportResult{}, ctx.Err()
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}

	returned := make(chan error, 1)
	go ed.RunHeadless(func() { returned <- ed.ReimportAsset("art/hero.skel.json") })
	select {
	case err := <-returned:
		if err != nil {
			t.Fatalf("ReimportAsset: %v", err)
		}
	case <-time.After(5 * time.Second):
		ed.CancelAssetsBuild()
		t.Fatal("ReimportAsset blocked the UI goroutine while the plugin importer ran")
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("plugin importer never started")
	}

	var again, build error
	ed.RunHeadless(func() {
		again = ed.ReimportAsset("art/hero.skel.json")
		build = ed.BuildAssets()
	})
	if !errors.Is(again, editor.ErrAssetsBuilding) {
		t.Fatalf("second ReimportAsset = %v, want ErrAssetsBuilding", again)
	}
	if !errors.Is(build, editor.ErrAssetsBuilding) {
		t.Fatalf("BuildAssets during plugin reimport = %v, want ErrAssetsBuilding", build)
	}

	ed.CancelAssetsBuild()
	if err := ed.WaitAssetsBuild(); !errors.Is(err, context.Canceled) {
		t.Fatalf("WaitAssetsBuild after cancel = %v, want context.Canceled", err)
	}
	if ed.AssetsBuilding() {
		t.Fatal("AssetsBuilding still true after the cancelled plugin reimport finished")
	}
}
