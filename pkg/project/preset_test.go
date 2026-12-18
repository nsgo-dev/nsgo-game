package project_test

import (
	"bytes"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

const presetFeaturesYAML = `version: 2
name: Demo
id: dev.nsgo.demo
appVersion: 0.1.0
window:
  width: 640
  height: 360
export:
  presets:
    - name: steam-demo
      platform: macos
      features: [demo, desktop]
      tags: [demo]
      include: [levels/act1/*]
      exclude: [levels/act2/*]
    - platform: android
      features: [mobile]
`

const presetOverridesYAML = `version: 2
name: Cave Run
id: dev.nsgo.caverun
appVersion: 1.0.0
window:
  width: 960
  height: 540
display:
  width: 480
  height: 270
  mode: fit
audio:
  master: 0.9
  buses:
    - name: music
      volume: 0.8
    - name: sfx
      volume: 1
export:
  output: dist
  presets:
    - name: steam-demo
      platform: macos
      targets: [macos_arm64]
      features: [demo, desktop]
      tags: [demo]
      exclude: [levels/act2/**]
    - name: steam-full
      platform: macos
      targets: [macos_arm64]
      features: [full, desktop]
      tags: [full]
    - name: android-lite
      platform: android
      targets: [android_arm64]
      features: [mobile, lite]
overrides:
  demo:
    name: Cave Run Demo
    window:
      title: Cave Run (Demo)
  lite:
    audio:
      master: 0.7
      buses:
        - name: sfx
          volume: 0.9
  mobile:
    display:
      mode: expand
      pixelSnap: true
`

func TestPresetFeatureFieldsRoundTrip(t *testing.T) {
	f, err := project.Parse([]byte(presetFeaturesYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	p := f.Export.Presets[0]
	if p.Name != "steam-demo" || len(p.Features) != 2 || p.Tags[0] != "demo" || p.Include[0] != "levels/act1/*" || p.Exclude[0] != "levels/act2/*" {
		t.Fatalf("preset = %+v", p)
	}
	encoded, err := project.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(encoded, []byte(presetFeaturesYAML)) {
		t.Fatalf("round trip changed the file:\ngot:\n%s\nwant:\n%s", encoded, presetFeaturesYAML)
	}

	c := f.Clone()
	c.Export.Presets[0].Name = "changed"
	c.Export.Presets[0].Features[0] = "changed"
	c.Export.Presets[0].Tags[0] = "changed"
	c.Export.Presets[0].Include[0] = "changed"
	c.Export.Presets[0].Exclude[0] = "changed"
	if again, err := project.Encode(f); err != nil || !bytes.Equal(again, encoded) {
		t.Fatalf("Clone shares preset fields with the original (err %v):\n%s", err, again)
	}
	if cloned, err := project.Encode(c); err != nil || !strings.Contains(string(cloned), "name: changed") || !strings.Contains(string(cloned), "exclude: [changed]") {
		t.Fatalf("Clone lost preset fields (err %v):\n%s", err, cloned)
	}
}

func TestNamedPresetsSamePlatformAndOverridesRoundTrip(t *testing.T) {
	f, err := project.Parse([]byte(presetOverridesYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(f.Export.Presets) != 3 {
		t.Fatalf("presets = %d, want 3", len(f.Export.Presets))
	}
	// BuildTargets deduplicates targets shared by multiple presets on the same platform.
	wantTargets := []string{"macos_arm64", "android_arm64"}
	if got := f.BuildTargets(); !slices.Equal(got, wantTargets) {
		t.Fatalf("BuildTargets = %v, want %v", got, wantTargets)
	}
	// PresetByName resolves named presets.
	demo, ok := f.PresetByName("steam-demo")
	if !ok || demo.Platform != "macos" || !slices.Equal(demo.Tags, []string{"demo"}) {
		t.Fatalf("PresetByName(steam-demo) = %+v, %v", demo, ok)
	}
	encoded, err := project.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(encoded, []byte(presetOverridesYAML)) {
		t.Fatalf("round trip changed the file:\ngot:\n%s\nwant:\n%s", encoded, presetOverridesYAML)
	}

	// Clone isolates Overrides deeply.
	cloned := f.Clone()
	*cloned.Overrides["mobile"].Display.Mode = "stretch"
	if got := *f.Overrides["mobile"].Display.Mode; got != "expand" {
		t.Fatalf("Clone aliased Overrides.mobile.display.mode: got %q, want expand", got)
	}
}

func TestFileForMergesOverridesInFeatureOrder(t *testing.T) {
	f := project.MustParse([]byte(presetOverridesYAML))

	// Mobile + lite applies mobile display override and lite audio override while keeping base window and display dimensions.
	mobileLite := f.For([]string{"mobile", "lite"})
	if mobileLite.Display.Width != 480 || mobileLite.Display.Height != 270 {
		t.Fatalf("base display dimensions lost: %+v", mobileLite.Display)
	}
	if mobileLite.Display.Mode != "expand" || !mobileLite.Display.PixelSnap {
		t.Fatalf("mobile display override not applied: %+v", mobileLite.Display)
	}
	if mobileLite.Audio == nil || mobileLite.Audio.Master == nil || *mobileLite.Audio.Master != 0.7 {
		t.Fatalf("lite audio.master not applied: %+v", mobileLite.Audio)
	}
	if len(mobileLite.Audio.Buses) != 1 || mobileLite.Audio.Buses[0].Name != "sfx" {
		t.Fatalf("lite audio.buses = %+v, want [sfx]", mobileLite.Audio.Buses)
	}
	if mobileLite.Overrides != nil {
		t.Fatalf("merged File should clear Overrides, got %+v", mobileLite.Overrides)
	}

	// Base file is untouched.
	if f.Display.Mode != "fit" || f.Name != "Cave Run" {
		t.Fatalf("For mutated base File: display.mode=%q name=%q", f.Display.Mode, f.Name)
	}

	// Demo override updates name and window.title.
	demo := f.For([]string{"desktop", "demo"})
	if demo.Name != "Cave Run Demo" || demo.Title() != "Cave Run (Demo)" {
		t.Fatalf("demo override = (name=%q, title=%q)", demo.Name, demo.Title())
	}

	// Later feature wins when two features override the same field.
	f2 := project.MustParse([]byte(`version: 2
name: Order
id: dev.nsgo.order
appVersion: 1.0.0
window: {width: 640, height: 360}
display: {width: 320, height: 180, mode: fit}
export:
  presets:
    - name: a
      platform: web
      features: [first, second]
overrides:
  first:
    display: {mode: fill}
  second:
    display: {mode: expand}
`))
	if got := f2.For([]string{"first", "second"}).Display.Mode; got != "expand" {
		t.Fatalf("For([first, second]).Display.Mode = %q, want expand", got)
	}
	if got := f2.For([]string{"second", "first"}).Display.Mode; got != "fill" {
		t.Fatalf("For([second, first]).Display.Mode = %q, want fill", got)
	}
	if got := f2.ResolveFieldSource("display.mode", []string{"first", "second"}); got != "second" {
		t.Fatalf("ResolveFieldSource = %q, want second", got)
	}
	if got := f2.OverrideFeaturesForField("display.mode"); !slices.Equal(got, []string{"first", "second"}) {
		t.Fatalf("OverrideFeaturesForField = %v, want [first second]", got)
	}
}

func TestPresetFeatureFieldsRefused(t *testing.T) {
	for _, tc := range []struct {
		name, from, to, want string
	}{
		{"name with space", "name: steam-demo", "name: steam demo", "export.presets[0].name"},
		{"name with slash", "name: steam-demo", "name: ../steam", "export.presets[0].name"},
		{"duplicate name", "- platform: android", "- name: steam-demo\n      platform: android", "export.presets[1].name"},
		{"shared platform without name", "- platform: android", "- platform: macos", "export.presets[1].name"},
		{"name collides with unnamed platform", "name: steam-demo", "name: android", "export.presets[1].name"},
		{"empty feature", "features: [demo, desktop]", `features: [demo, ""]`, "export.presets[0].features[1]"},
		{"feature with comma", "features: [demo, desktop]", `features: ["demo,x", desktop]`, "export.presets[0].features[0]"},
		{"duplicate feature", "features: [demo, desktop]", "features: [demo, demo]", "export.presets[0].features[1]"},
		{"bad build tag", "tags: [demo]", "tags: [demo-build]", "export.presets[0].tags[0]"},
		{"duplicate build tag", "tags: [demo]", "tags: [demo, demo]", "export.presets[0].tags[1]"},
		{"bad pattern", "include: [levels/act1/*]", "include: ['levels/[act1']", "export.presets[0].include[0]"},
		{"pattern outside the project", "exclude: [levels/act2/*]", "exclude: [../secret/*]", "export.presets[0].exclude[0]"},
		{"absolute pattern", "exclude: [levels/act2/*]", "exclude: [/levels/*]", "export.presets[0].exclude[0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := strings.Replace(presetFeaturesYAML, tc.from, tc.to, 1)
			if raw == presetFeaturesYAML {
				t.Fatalf("replacement %q not found", tc.from)
			}
			_, err := project.Parse([]byte(raw))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want one naming %s", err, tc.want)
			}
		})
	}
}

func TestOverridesValidationRefusesUnknownFeaturesAndFields(t *testing.T) {
	base := `version: 2
name: Demo
id: dev.nsgo.demo
appVersion: 0.1.0
window: {width: 640, height: 360}
display: {width: 320, height: 180, mode: fit}
`
	for _, tc := range []struct {
		name string
		add  string
		want string
	}{
		{
			name: "unknown feature",
			add:  "overrides:\n  undeclared:\n    display: {mode: expand}\n",
			want: "overrides.undeclared",
		},
		{
			name: "unknown field inside override",
			add:  "overrides:\n  mobile:\n    bogus: true\n",
			want: "bogus",
		},
		{
			name: "unknown field inside display override",
			add:  "overrides:\n  mobile:\n    display: {nope: 1}\n",
			want: "nope",
		},
		{
			name: "invalid display mode in override",
			add:  "overrides:\n  mobile:\n    display: {mode: warped}\n",
			want: "overrides.mobile.display.mode",
		},
		{
			name: "negative window width in override",
			add:  "overrides:\n  desktop:\n    window: {width: -10}\n",
			want: "overrides.desktop.window",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := project.Parse([]byte(base + tc.add))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want one naming %q", err, tc.want)
			}
		})
	}
}

func TestMatchAssetPatternAndPresetFilter(t *testing.T) {
	cases := []struct {
		pat, path string
		want      bool
	}{
		{"levels/act2/**", "levels/act2/boss.tmj", true},
		{"levels/act2/**", "levels/act2/sub/room.tmj", true},
		{"levels/act2/**", "levels/act1/start.tmj", false},
		{"**/*.debug.png", "hero.debug.png", true},
		{"**/*.debug.png", "art/sprites/hero.debug.png", true},
		{"**/*.debug.png", "art/sprites/hero.png", false},
		{"levels/**/secret.yaml", "levels/secret.yaml", true},
		{"levels/**/secret.yaml", "levels/a/b/secret.yaml", true},
		{"levels/act1/*", "levels/act1/map.tmj", true},
		{"levels/act1/*", "levels/act1/sub/map.tmj", false},
	}
	for _, tc := range cases {
		if got := project.MatchAssetPattern(tc.pat, tc.path); got != tc.want {
			t.Errorf("MatchAssetPattern(%q, %q) = %v, want %v", tc.pat, tc.path, got, tc.want)
		}
	}

	p := project.Preset{
		Name:     "steam-demo",
		Platform: "macos",
		Include:  []string{"levels/**", "ui/*"},
		Exclude:  []string{"levels/act2/**"},
	}
	if !p.MatchAsset("levels/act1/intro.tmj") {
		t.Error("expected levels/act1/intro.tmj to be included")
	}
	if p.MatchAsset("levels/act2/final/boss.tmj") {
		t.Error("expected levels/act2/final/boss.tmj to be excluded")
	}
	if !p.MatchAsset("ui/hud.png") {
		t.Error("expected ui/hud.png to be included")
	}
	if p.MatchAsset("music/theme.ogg") {
		t.Error("expected music/theme.ogg to be excluded by include filter")
	}
}

func TestRuntimeFeaturesAndHasFeature(t *testing.T) {
	t.Cleanup(func() { project.SetFeatures(nil) })

	// Platform and build-mode features are always present.
	switch runtime.GOOS {
	case "darwin":
		if !project.HasFeature("desktop") || !project.HasFeature("macos") {
			t.Fatalf("Features() = %v, want desktop and macos on darwin", project.Features())
		}
	case "linux":
		if !project.HasFeature("desktop") || !project.HasFeature("linux") {
			t.Fatalf("Features() = %v, want desktop and linux on linux", project.Features())
		}
	case "windows":
		if !project.HasFeature("desktop") || !project.HasFeature("windows") {
			t.Fatalf("Features() = %v, want desktop and windows on windows", project.Features())
		}
	}
	if !project.HasFeature("debug") && !project.HasFeature("release") {
		t.Fatalf("Features() = %v, want debug or release", project.Features())
	}
	if project.HasFeature("demo") {
		t.Fatalf("unexpected demo feature before SetFeatures")
	}

	project.SetFeatures([]string{"demo", "lite", "demo"})
	if !project.HasFeature("demo") || !project.HasFeature("lite") {
		t.Fatalf("Features() = %v, want demo and lite", project.Features())
	}
	// Deduplicated.
	feats := project.Features()
	count := 0
	for _, f := range feats {
		if f == "demo" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("demo appeared %d times in %v, want 1", count, feats)
	}
}
