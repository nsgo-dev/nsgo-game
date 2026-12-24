package project_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo/targets"
)

func TestParseNSGoSettings(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want project.NSGoSettings
		dev  string
	}{
		{
			name: "trimmed",
			yaml: "name: ' Pocket Desk '\nid: \" dev.nsgo.pocket \"\nversion: ' 1.2.0'\ndev:\n  target: ' web '\nbuild:\n  output: ' dist/out '\n  targets: [' macos_arm64 ', '', ' web']\n",
			want: project.NSGoSettings{Name: "Pocket Desk", ID: "dev.nsgo.pocket", Version: "1.2.0", Dev: "web", BuildOutput: "dist/out", BuildTargets: []string{"macos_arm64", "web"}},
			dev:  "web",
		},
		{
			name: "no dev",
			yaml: "name: A\nbuild:\n  targets: [web]\n",
			want: project.NSGoSettings{Name: "A", BuildTargets: []string{"web"}},
			dev:  "native",
		},
		{
			name: "unknown keys ignored",
			yaml: "name: A\nicon:\n  png: assets/Icon.png\nfuture_section: {nested: true}\ndev:\n  target: tvos_simulator\n  hot_reload: false\nbuild:\n  installers: false\n",
			want: project.NSGoSettings{Name: "A", Dev: "tvos_simulator"},
			dev:  "tvos_simulator",
		},
		{
			name: "empty file",
			yaml: "",
			dev:  "native",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := project.ParseNSGoSettings([]byte(tc.yaml))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseNSGoSettings = %+v, want %+v", got, tc.want)
			}
			if got.DevTarget() != tc.dev {
				t.Fatalf("DevTarget() = %q, want %q", got.DevTarget(), tc.dev)
			}
		})
	}
	if _, err := project.ParseNSGoSettings([]byte("name: [broken")); err == nil {
		t.Fatal("malformed YAML parsed")
	}
}

func TestParseNSGoSettingsEveryDevTarget(t *testing.T) {
	// Every value nsgo dev -target accepts (targets.DevNames).
	devTargets := []string{
		"native", "tui", "web", "ios", "ios_simulator", "tvos", "tvos_simulator", "watchos", "watchos_simulator", "android",
		"miniprogram_wechat", "miniprogram_qq", "miniprogram_alipay", "miniprogram_douyin", "minigame_wechat", "minigame_douyin",
	}
	for _, target := range devTargets {
		got, err := project.ParseNSGoSettings([]byte("dev:\n  target: " + target + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		if got.DevTarget() != target {
			t.Errorf("DevTarget() = %q, want %q", got.DevTarget(), target)
		}
		if !project.ValidDevTarget(target) {
			t.Errorf("ValidDevTarget(%q) = false", target)
		}
	}
	for _, target := range []string{"", "macos_arm64", "android_arm64", "tui_linux_x64", "miniprogram", "minigame_nowhere", "NATIVE"} {
		if project.ValidDevTarget(target) {
			t.Errorf("ValidDevTarget(%q) = true", target)
		}
	}
}

func TestReadNSGoSettings(t *testing.T) {
	dir := t.TempDir()
	if _, err := project.ReadNSGoSettings(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing nsgo.yaml: %v, want fs.ErrNotExist", err)
	}
	if err := os.WriteFile(filepath.Join(dir, project.NSGoFileName), []byte("name: A\ndev:\n  target: android\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := project.ReadNSGoSettings(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "A" || got.DevTarget() != "android" {
		t.Fatalf("ReadNSGoSettings = %+v", got)
	}
}

func TestPresetTargetsFollowNSGo(t *testing.T) {
	for _, target := range targets.Names() {
		platform, _, _ := strings.Cut(target, "_")
		if !slices.Contains(project.Platforms, platform) {
			continue
		}
		data := []byte("version: 2\nname: Demo\nid: dev.example.demo\nappVersion: 1.0.0\nwindow: {width: 480, height: 640}\nexport:\n  presets:\n    - platform: " + platform + "\n      targets: [" + target + "]\n")
		if _, err := project.Parse(data); err != nil {
			t.Errorf("preset %s target %s: %v", platform, target, err)
		}
		if !slices.Contains(project.TargetsOf(platform), target) {
			t.Errorf("TargetsOf(%s) = %v, missing %s", platform, project.TargetsOf(platform), target)
		}
	}
	if got := project.TargetsOf("tui"); got != nil {
		t.Fatalf("TargetsOf(tui) = %v, want none: tui is no preset platform", got)
	}
}

func TestMacOSUniversalPreset(t *testing.T) {
	f, err := project.Parse([]byte("version: 2\nname: Demo\nid: dev.example.demo\nappVersion: 1.0.0\nwindow: {width: 480, height: 640}\nexport:\n  presets:\n    - platform: macos\n      targets: [macos_universal]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.BuildTargets(); !slices.Equal(got, []string{"macos_universal"}) {
		t.Fatalf("BuildTargets = %v", got)
	}
	if !slices.Contains(project.TargetsOf("macos"), "macos_universal") {
		t.Fatalf("TargetsOf(macos) = %v", project.TargetsOf("macos"))
	}
	if !slices.Contains(project.BuiltinFeatures(), "macos_universal") {
		t.Fatal("macos_universal is no built-in feature")
	}
}
