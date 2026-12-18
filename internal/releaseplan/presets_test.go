package releaseplan

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

func TestTwoPresetsForOnePlatformBuildToSeparateOutputsTagsAndAssets(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, project.NSGoFileName), []byte("name: Cave Run\nid: dev.nsgo.caverun\nversion: 1.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{
		"resources/levels/act1/intro.tmj",
		"resources/levels/act2/final/boss.tmj",
		"assets/levels/act1/map.tmj",
		"assets/levels/act2/secret.tmj",
	} {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	f := project.MustParse([]byte(`version: 2
name: Cave Run
id: dev.nsgo.caverun
appVersion: 1.0.0
window: {width: 960, height: 540}
display: {width: 480, height: 270, mode: fit}
export:
  output: dist
  presets:
    - name: steam-demo
      platform: macos
      targets: [macos_arm64]
      features: [demo, desktop]
      tags: [demo]
      exclude: [resources/levels/act2/**, assets/levels/act2/**]
    - name: steam-full
      platform: macos
      targets: [macos_arm64]
      features: [full, desktop]
      tags: [full]
overrides:
  demo:
    name: Cave Run Demo
  full:
    display: {mode: expand}
`))
	settings := SettingsFromProject(f)
	host := AllTargetsHost()

	// Building each named preset separately produces separate outputs, tags, ldflags, and asset sets.
	demoPlan, err := Build(dir, Options{Preset: "steam-demo", Host: host}, settings)
	if err != nil {
		t.Fatalf("Build(steam-demo): %v", err)
	}
	fullPlan, err := Build(dir, Options{Preset: "steam-full", Host: host}, settings)
	if err != nil {
		t.Fatalf("Build(steam-full): %v", err)
	}

	if demoPlan.OutputDir == fullPlan.OutputDir {
		t.Fatalf("presets share OutputDir %q; want separate outputs", demoPlan.OutputDir)
	}
	if demoPlan.OutputDir != filepath.Join(dir, "dist", "steam-demo") {
		t.Fatalf("demo OutputDir = %q, want .../dist/steam-demo", demoPlan.OutputDir)
	}
	if fullPlan.OutputDir != filepath.Join(dir, "dist", "steam-full") {
		t.Fatalf("full OutputDir = %q, want .../dist/steam-full", fullPlan.OutputDir)
	}
	if !slices.Equal(demoPlan.Env, []string{"GOFLAGS=-tags=release,demo"}) {
		t.Fatalf("demo Env = %v, want [GOFLAGS=-tags=release,demo]", demoPlan.Env)
	}
	if !slices.Equal(fullPlan.Env, []string{"GOFLAGS=-tags=release,full"}) {
		t.Fatalf("full Env = %v, want [GOFLAGS=-tags=release,full]", fullPlan.Env)
	}
	if !slices.Contains(demoPlan.Args, "-X github.com/nsgo-dev/nsgo-game/pkg/project.buildFeatures=demo,desktop") {
		t.Fatalf("demo Args = %q, missing buildFeatures ldflag", demoPlan.Args)
	}
	if !slices.Contains(fullPlan.Args, "-X github.com/nsgo-dev/nsgo-game/pkg/project.buildFeatures=full,desktop") {
		t.Fatalf("full Args = %q, missing buildFeatures ldflag", fullPlan.Args)
	}
	wantExcluded := []string{"assets/levels/act2/secret.tmj", "resources/levels/act2/final/boss.tmj"}
	if !slices.Equal(demoPlan.ExcludedAssets, wantExcluded) {
		t.Fatalf("demo ExcludedAssets = %v, want %v", demoPlan.ExcludedAssets, wantExcluded)
	}
	if len(fullPlan.ExcludedAssets) != 0 {
		t.Fatalf("full ExcludedAssets = %v, want empty", fullPlan.ExcludedAssets)
	}

	// Building without -preset splits into two separate PresetBuilds in declaration order.
	allPlan, err := Build(dir, Options{Host: host}, settings)
	if err != nil {
		t.Fatalf("Build(all): %v", err)
	}
	if len(allPlan.Builds) != 2 {
		t.Fatalf("len(allPlan.Builds) = %d, want 2", len(allPlan.Builds))
	}
	if allPlan.Builds[0].PresetName != "steam-demo" || allPlan.Builds[1].PresetName != "steam-full" {
		t.Fatalf("build preset order = [%s, %s], want [steam-demo, steam-full]", allPlan.Builds[0].PresetName, allPlan.Builds[1].PresetName)
	}
	if allPlan.Builds[0].OutputDir == allPlan.Builds[1].OutputDir {
		t.Fatalf("split builds share OutputDir %q", allPlan.Builds[0].OutputDir)
	}
	var dry bytes.Buffer
	WriteDryRun(&dry, allPlan)
	if !strings.Contains(dry.String(), "# preset steam-demo (macos)") || !strings.Contains(dry.String(), "# preset steam-full (macos)") {
		t.Fatalf("WriteDryRun missing preset headers:\n%s", dry.String())
	}

	// Unknown preset returns ErrUnknownPreset.
	if _, err := Build(dir, Options{Preset: "nonexistent", Host: host}, settings); !errors.Is(err, ErrUnknownPreset) {
		t.Fatalf("unknown preset err = %v, want ErrUnknownPreset", err)
	}
}

func TestPreparePresetBuildStagesExcludedResourcesWritesFeaturesAndRestores(t *testing.T) {
	dir := t.TempDir()
	act1 := filepath.Join(dir, "resources", "levels", "act1", "intro.tmj")
	act2 := filepath.Join(dir, "resources", "levels", "act2", "boss.tmj")
	for _, p := range []string{act1, act2} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("map"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	pb := PresetBuild{
		PresetName:     "steam-demo",
		Platform:       "macos",
		Features:       []string{"demo", "desktop"},
		Exclude:        []string{"resources/levels/act2/**"},
		ExcludedAssets: []string{"resources/levels/act2/boss.tmj"},
	}

	cleanup, err := PreparePresetBuild(dir, nil, pb)
	if err != nil {
		t.Fatalf("PreparePresetBuild: %v", err)
	}
	// Generated features.go exists and is //go:build free.
	featSrc, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(FeaturesFileRelPath)))
	if err != nil {
		t.Fatalf("read generated features.go: %v", err)
	}
	if strings.Contains(string(featSrc), "//go:build") {
		t.Fatalf("features.go must not have //go:build:\n%s", featSrc)
	}
	if !strings.Contains(string(featSrc), `var Features = []string{"demo", "desktop"}`) {
		t.Fatalf("features.go missing Features slice:\n%s", featSrc)
	}
	// Excluded resource is absent during build while included resource remains.
	if _, err := os.Stat(act2); !os.IsNotExist(err) {
		t.Fatalf("act2 should be staged out during build, stat err = %v", err)
	}
	if _, err := os.Stat(act1); err != nil {
		t.Fatalf("act1 should stay present during build: %v", err)
	}

	if err := cleanup(); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	// Excluded resource is restored after build.
	if data, err := os.ReadFile(act2); err != nil || string(data) != "map" {
		t.Fatalf("act2 after cleanup = (%q, %v), want (map, nil)", data, err)
	}
}

func TestHasFeatureInCompiledReleaseBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping release binary compilation in -short mode")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	// Build a tiny main program inside a temp directory inside this module's workspace (or with replace)
	// using the exact GOFLAGS tag and -ldflags produced by releaseplan.
	tmp := t.TempDir()
	goMod := "module example.com/featureprobe\n\ngo 1.24.0\n\nrequire github.com/nsgo-dev/nsgo-game v0.0.0\n\nreplace github.com/nsgo-dev/nsgo-game => " + repoRoot + "\n"
	if err := os.WriteFile(filepath.Join(tmp, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}
	// Copy go.sum so module resolution uses the repo's exact dependencies without network.
	if sumData, err := os.ReadFile(filepath.Join(repoRoot, "go.sum")); err == nil {
		if err := os.WriteFile(filepath.Join(tmp, "go.sum"), sumData, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := WriteFeaturesFile(tmp, "steam-demo", []string{"demo", "lite"}); err != nil {
		t.Fatal(err)
	}
	mainSrc := `package main

import (
	"encoding/json"
	"os"

	_ "example.com/featureprobe/internal/buildfeatures"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

func main() {
	f := project.MustParse([]byte("version: 2\nname: Probe\nid: dev.nsgo.probe\nappVersion: 1.0.0\nwindow: {width: 640, height: 360}\ndisplay: {width: 320, height: 180, mode: fit}\nexport:\n  presets:\n    - name: steam-demo\n      platform: macos\n      features: [demo, lite]\noverrides:\n  demo:\n    name: Probe Demo\n  lite:\n    display: {mode: expand}\n"))
	resolved := f.For(project.Features())
	out := struct {
		Features   []string
		HasDemo    bool
		HasRelease bool
		HasDesktop bool
		HasDebug   bool
		Name       string
		Mode       string
	}{
		Features:   project.Features(),
		HasDemo:    project.HasFeature("demo"),
		HasRelease: project.HasFeature("release"),
		HasDesktop: project.HasFeature("desktop"),
		HasDebug:   project.HasFeature("debug"),
		Name:       resolved.Name,
		Mode:       resolved.Display.Mode,
	}
	_ = json.NewEncoder(os.Stdout).Encode(out)
}
`
	if err := os.WriteFile(filepath.Join(tmp, "main.go"), []byte(mainSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	bin := filepath.Join(tmp, "probe")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	ldflag := FeaturesLDFlag([]string{"demo", "lite"})
	cmd := exec.Command("go", "build", "-mod=mod", "-ldflags", ldflag, "-o", bin, ".")
	cmd.Dir = tmp
	cmd.Env = ApplyEnv(os.Environ(), ReleaseEnvWithTags([]string{"demo"}))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build release probe failed: %v\n%s", err, out)
	}

	outBytes, err := exec.Command(bin).Output()
	if err != nil {
		t.Fatalf("run release probe failed: %v", err)
	}
	var got struct {
		Features   []string
		HasDemo    bool
		HasRelease bool
		HasDesktop bool
		HasDebug   bool
		Name       string
		Mode       string
	}
	if err := json.Unmarshal(outBytes, &got); err != nil {
		t.Fatalf("decode probe output %q: %v", outBytes, err)
	}
	if !got.HasDemo || !got.HasRelease || !got.HasDesktop || got.HasDebug {
		t.Fatalf("release probe features = %+v, want HasDemo=true HasRelease=true HasDesktop=true HasDebug=false", got)
	}
	if got.Name != "Probe Demo" || got.Mode != "expand" {
		t.Fatalf("resolved overrides = (name=%q, mode=%q), want (Probe Demo, expand)", got.Name, got.Mode)
	}
}
