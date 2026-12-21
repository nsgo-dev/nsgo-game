package releaseplan

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	toolingassets "github.com/nsgo-dev/nsgo-game/pkg/tooling/assets"
)

const miniGameNSGo = "name: Tap Tap\nid: dev.nsgo.taptap\nversion: 1.2.0\n# keep me\nminigame:\n  orientation: landscape\n"

// writeMiniGameProject writes a project with resources in three groups: boot (main), level1 (a subpackage) and music (remote).
func writeMiniGameProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		project.NSGoFileName:         miniGameNSGo,
		"resources/boot/logo.png":    "boot",
		"resources/level1/map.tmj":   "level-one",
		"resources/level1/tiles.png": "tiles",
		"resources/music/theme.ogg":  "music-bytes",
	})
	return dir
}

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func miniGamePreset(targets ...string) project.Preset {
	return project.Preset{
		Platform: "minigame",
		Targets:  targets,
		Delivery: &project.AssetDelivery{
			Main:        []string{"boot"},
			Subpackages: map[string][]string{"chapter1": {"level1"}},
			Remote:      []string{"music"},
		},
	}
}

func TestMiniGameIsExperimental(t *testing.T) {
	info, ok := ExperimentalInfoFor("minigame_wechat")
	if !ok || info.Platform != "minigame" || !strings.Contains(info.IssueURL, "/2671") {
		t.Fatalf("ExperimentalInfoFor(minigame_wechat) = %+v, %v", info, ok)
	}
}

func TestReleaseTreeDir(t *testing.T) {
	out := filepath.Join("p", "dist")
	for target, want := range map[string]string{
		"minigame_wechat":    filepath.Join(out, "releases", "minigame", "wechat"),
		"miniprogram_douyin": filepath.Join(out, "releases", "miniprogram", "douyin"),
		"minigame":           "",
		"web":                "",
		"macos_arm64":        "",
	} {
		if got := ReleaseTreeDir(out, target); got != want {
			t.Errorf("ReleaseTreeDir(%q) = %q, want %q", target, got, want)
		}
	}
}

func TestReadNSGoSettingsReadsMiniGameAppIDs(t *testing.T) {
	got, err := parseNSGoSettings("nsgo.yaml", []byte("name: A\nminiprogram:\n  appid:\n    wechat: wx1111\nminigame:\n  appid:\n    wechat: ' wx2222 '\n    douyin: ''\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.MiniGameAppID, map[string]string{"wechat": "wx2222"}) || got.MiniProgramAppID["wechat"] != "wx1111" {
		t.Fatalf("mini game AppIDs = %v, mini program = %v", got.MiniGameAppID, got.MiniProgramAppID)
	}
}

// TestPreparePresetBuildWritesMiniGameSubpackagesAndRestores checks that a mini game preset's delivery reaches nsgo build as nsgo.yaml's minigame.subpackages, and that nsgo.yaml is as it was afterwards.
func TestPreparePresetBuildWritesMiniGameSubpackagesAndRestores(t *testing.T) {
	dir := writeMiniGameProject(t)
	plan, err := Build(dir, Options{}, Settings{Targets: []string{"minigame_wechat"}, Presets: []project.Preset{miniGamePreset("minigame_wechat")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Builds) != 1 || len(plan.Builds[0].Deliveries) != 1 {
		t.Fatalf("builds = %+v", plan.Builds)
	}
	cleanup, err := PreparePresetBuild(dir, nil, plan.Builds[0])
	if err != nil {
		t.Fatal(err)
	}
	during, err := os.ReadFile(filepath.Join(dir, project.NSGoFileName))
	if err != nil {
		t.Fatal(err)
	}
	subs, err := project.NSGoMiniGameSubpackages(during)
	if err != nil {
		t.Fatal(err)
	}
	if want := []project.NSGoMiniGameSubpackage{{Name: "chapter1", Resources: []string{"level1"}}}; !reflect.DeepEqual(subs, want) {
		t.Fatalf("nsgo.yaml during the build lists %+v, want %+v:\n%s", subs, want, during)
	}
	if !strings.Contains(string(during), "# keep me") || !strings.Contains(string(during), "orientation: landscape") {
		t.Fatalf("nsgo.yaml lost its other keys during the build:\n%s", during)
	}
	if err := cleanup(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(filepath.Join(dir, project.NSGoFileName))
	if err != nil || string(after) != miniGameNSGo {
		t.Fatalf("nsgo.yaml after the build (%v):\n%s", err, after)
	}
}

func TestPreparePresetBuildLeavesNSGoAloneWithoutAMiniGameDelivery(t *testing.T) {
	dir := writeMiniGameProject(t)
	for _, pb := range []PresetBuild{
		{Targets: []string{"web"}},
		{Targets: []string{"minigame_wechat"}},
		{Targets: []string{"miniprogram_wechat"}, Deliveries: []DeliveryPlan{{Target: "miniprogram_wechat", Report: toolingassets.Report{Subpackages: []toolingassets.Package{{Name: "a", Files: []toolingassets.File{{Path: "a/b"}}}}}}}},
	} {
		cleanup, err := PreparePresetBuild(dir, nil, pb)
		if err != nil {
			t.Fatal(err)
		}
		if err := cleanup(); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(filepath.Join(dir, project.NSGoFileName)); string(got) != miniGameNSGo {
			t.Fatalf("%v changed nsgo.yaml:\n%s", pb.Targets, got)
		}
	}
}

func TestMiniGameSubpackagesForRefusesDisagreeingDeliveries(t *testing.T) {
	sub := func(name string) toolingassets.Report {
		return toolingassets.Report{Subpackages: []toolingassets.Package{{Name: name, Files: []toolingassets.File{{Path: "level1/a"}}}}}
	}
	same := PresetBuild{Deliveries: []DeliveryPlan{{Target: "minigame_wechat", Report: sub("chapter1")}, {Target: "minigame_douyin", Report: sub("chapter1")}}}
	if got, ok, err := MiniGameSubpackagesFor(same); err != nil || !ok || len(got) != 1 {
		t.Fatalf("agreeing deliveries = %+v, %v, %v", got, ok, err)
	}
	differ := PresetBuild{Deliveries: []DeliveryPlan{{Target: "minigame_wechat", Report: sub("chapter1")}, {Target: "minigame_douyin", Report: sub("chapter2")}}}
	if _, _, err := MiniGameSubpackagesFor(differ); err == nil {
		t.Fatal("deliveries placing groups in different subpackages in one build were accepted")
	}
}

func TestPlanRefusesAMiniGameSubpackageNameNSGoRefuses(t *testing.T) {
	dir := writeMiniGameProject(t)
	preset := miniGamePreset("minigame_wechat")
	preset.Delivery.Subpackages = map[string][]string{"nsgo-app": {"level1"}}
	_, err := Build(dir, Options{}, Settings{Targets: []string{"minigame_wechat"}, Presets: []project.Preset{preset}})
	if err == nil || !strings.Contains(err.Error(), "nsgo-app") {
		t.Fatalf("Build = %v, want a refusal naming nsgo-app", err)
	}
}

// TestApplyDeliveriesLaysOutTheReleaseCopies stands in for nsgo build: it writes each target's package and the copy nsgo build makes under releases/, then checks that the copy, which nsgo publish miniprogram uploads, gets the layout too, and that a preset naming only its platform covers each target.
func TestApplyDeliveriesLaysOutTheReleaseCopies(t *testing.T) {
	dir := writeMiniGameProject(t)
	plan, err := Build(dir, Options{}, Settings{Targets: []string{"minigame"}, Presets: []project.Preset{miniGamePreset()}})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Deliveries) != 1 || plan.Deliveries[0].Target != "minigame" {
		t.Fatalf("deliveries = %+v", plan.Deliveries)
	}
	built := map[string]string{
		"game.json":                                     `{"subpackages":[{"name":"nsgo-app","root":"nsgo-app/"},{"name":"chapter1","root":"subpackages/chapter1/"}]}`,
		"nsgo-app/app.wasm.br":                          "wasm",
		"resources/boot/logo.png":                       "boot",
		"resources/music/theme.ogg":                     "music-bytes",
		"subpackages/chapter1/game.js":                  "",
		"subpackages/chapter1/resources/level1/map.tmj": "level-one",
	}
	for _, target := range []string{"minigame_wechat", "minigame_douyin"} {
		writeTree(t, filepath.Join(plan.OutputDir, "Tap Tap-1.2.0-"+target), built)
		writeTree(t, ReleaseTreeDir(plan.OutputDir, target), built)
	}
	applied, err := ApplyDeliveries(plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != 2 || applied[0].Target != "minigame_wechat" || applied[1].Target != "minigame_douyin" {
		t.Fatalf("applied = %+v, want one per mini game target", applied)
	}
	for _, target := range []string{"minigame_wechat", "minigame_douyin"} {
		for _, root := range []string{filepath.Join(plan.OutputDir, "Tap Tap-1.2.0-"+target), ReleaseTreeDir(plan.OutputDir, target)} {
			if _, err := os.Stat(filepath.Join(root, "resources", "music", "theme.ogg")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s still ships the remote group: %v", root, err)
			}
			if _, err := os.Stat(filepath.Join(root, "subpackages", "chapter1", "resources", "level1", "map.tmj")); err != nil {
				t.Errorf("%s lost NSGo's subpackage: %v", root, err)
			}
		}
		if _, err := os.Stat(filepath.Join(plan.OutputDir, "remote", target, "remote.yaml")); err != nil {
			t.Errorf("no remote manifest for %s: %v", target, err)
		}
	}
}

// TestApplyDeliveriesMovesMiniProgramSubpackagesInTheReleaseCopy covers the mini program targets, for which NSGo has no subpackage key: the files are moved after the build, in the package and in the copy under releases/ alike.
func TestApplyDeliveriesMovesMiniProgramSubpackagesInTheReleaseCopy(t *testing.T) {
	dir := writeMiniGameProject(t)
	preset := miniGamePreset("miniprogram_wechat")
	preset.Platform = "miniprogram"
	preset.Delivery.Remote = nil
	plan, err := Build(dir, Options{}, Settings{Targets: []string{"miniprogram_wechat"}, Presets: []project.Preset{preset}})
	if err != nil {
		t.Fatal(err)
	}
	built := map[string]string{
		"app.json":                   `{"pages":["index"],"subPackages":[{"root":"nsgo-app","pages":["index"]}]}`,
		"resources/boot/logo.png":    "boot",
		"resources/level1/map.tmj":   "level-one",
		"resources/level1/tiles.png": "tiles",
		"resources/music/theme.ogg":  "music-bytes",
	}
	pkgDir := filepath.Join(plan.OutputDir, "Tap Tap-1.2.0-miniprogram_wechat")
	releaseDir := ReleaseTreeDir(plan.OutputDir, "miniprogram_wechat")
	writeTree(t, pkgDir, built)
	writeTree(t, releaseDir, built)
	if _, err := ApplyDeliveries(plan); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{pkgDir, releaseDir} {
		if _, err := os.Stat(filepath.Join(root, "subpackages", "chapter1", "resources", "level1", "map.tmj")); err != nil {
			t.Errorf("%s: level1 not moved into its subpackage: %v", root, err)
		}
		raw, err := os.ReadFile(filepath.Join(root, "app.json"))
		if err != nil || !strings.Contains(string(raw), `"subpackages/chapter1"`) {
			t.Errorf("%s: app.json does not declare chapter1 (%v):\n%s", root, err, raw)
		}
	}
}

// TestFilterResourcesMatchesTheMiniGameReleasePlan predicts a mini game release's packages the way an outside tool would, with MeasureDir, the exported FilterResources and LayoutWithOptions, and checks the result against the delivery report the release plan computes for the same preset, include/exclude filter and pruned assets.
func TestFilterResourcesMatchesTheMiniGameReleasePlan(t *testing.T) {
	dir := writeMiniGameProject(t)
	writeTree(t, dir, map[string]string{
		"resources/boot/notes.txt":    "notes",
		"resources/level1/debug.png":  "debug-only",
		"resources/level1/unused.png": "unused",
		"resources/icon.png":          "icon",
		"resources/readme.txt":        "readme",
	})
	preset := miniGamePreset("minigame_wechat")
	preset.Include = []string{"resources/**/*.png", "resources/**/*.tmj", "resources/**/*.ogg"}
	preset.Exclude = []string{"resources/level1/debug.png"}
	opts := Options{PruneUnused: true, Keep: []string{"resources/boot/**", "resources/level1/map.tmj", "resources/level1/tiles.png", "resources/level1/debug.png", "resources/music/**", "resources/*"}}
	plan, err := Build(dir, opts, Settings{Targets: []string{"minigame_wechat"}, Presets: []project.Preset{preset}})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plan.PrunedAssets, []string{"resources/level1/unused.png"}) {
		t.Fatalf("PrunedAssets = %v, want [resources/level1/unused.png]", plan.PrunedAssets)
	}
	if len(plan.Deliveries) != 1 {
		t.Fatalf("Deliveries = %+v, want one", plan.Deliveries)
	}

	groups, loose, err := toolingassets.MeasureDir(filepath.Join(dir, "resources"))
	if err != nil {
		t.Fatal(err)
	}
	fg, fl := toolingassets.FilterResources(groups, loose, preset, plan.PrunedAssets)
	predicted, err := toolingassets.LayoutWithOptions(toolingassets.LayoutOptions{Platform: "minigame_wechat", Delivery: preset.Delivery, Groups: fg, MainExtras: fl})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(predicted, plan.Deliveries[0].Report) {
		t.Fatalf("predicted report = %+v, release plan report = %+v", predicted, plan.Deliveries[0].Report)
	}

	var shipped []string
	for _, f := range predicted.Main.Files {
		shipped = append(shipped, f.Path)
	}
	for _, p := range predicted.Subpackages {
		for _, f := range p.Files {
			shipped = append(shipped, p.Name+":"+f.Path)
		}
	}
	for _, f := range predicted.Remote {
		shipped = append(shipped, "remote:"+f.Path)
	}
	want := []string{"boot/logo.png", "icon.png", "chapter1:level1/map.tmj", "chapter1:level1/tiles.png", "remote:music/theme.ogg"}
	if !reflect.DeepEqual(shipped, want) {
		t.Fatalf("shipped files = %v, want %v", shipped, want)
	}
}
