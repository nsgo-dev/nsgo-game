package project_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

const templateNSGo = `name: Starter Game
id: dev.nsgo.startergame
version: 0.1.0
game: true
appearance: light

# A comment above dev.
dev:
  # native: this machine's backend.
  target: native

build:
  output: dist
  # true opens the output directory after building.
  open: false
  targets: [macos_arm64, web] # what to build
`

func TestSyncNSGoSetsOwnedFieldsAndKeepsTheRest(t *testing.T) {
	f := project.MustParse(readGolden(t))
	if err := f.CheckNSGo([]byte(templateNSGo)); err == nil {
		t.Fatal("CheckNSGo accepted an nsgo.yaml that disagrees")
	} else {
		for _, key := range []string{"name", "id", "appearance", "build.targets"} {
			if !strings.Contains(err.Error(), key+" is") {
				t.Fatalf("CheckNSGo error %q does not name %s", err, key)
			}
		}
		if strings.Contains(err.Error(), "build.output is") {
			t.Fatalf("CheckNSGo error %q names build.output, which agrees", err)
		}
	}

	out, err := f.SyncNSGo([]byte(templateNSGo))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.CheckNSGo(out); err != nil {
		t.Fatalf("CheckNSGo after SyncNSGo: %v\n%s", err, out)
	}
	for _, want := range []string{
		"name: Cave Run\n",
		"id: dev.nsgo.game.examples.caverun\n",
		"game: true\n",
		"appearance: dark\n",
		"# A comment above dev.\n",
		"# native: this machine's backend.\n",
		"open: false\n",
		"targets: [windows_x64, web] # what to build\n",
	} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("SyncNSGo output lacks %q:\n%s", want, out)
		}
	}
	// CheckNSGo also accepts an nsgo.yaml listing all BuildTargets (including Apple targets).
	allTargetsNSGo := strings.Replace(string(out), "targets: [windows_x64, web]", "targets: [macos, windows_x64, web]", 1)
	if err := f.CheckNSGo([]byte(allTargetsNSGo)); err != nil {
		t.Fatalf("CheckNSGo with full BuildTargets: %v", err)
	}
	again, err := f.SyncNSGo(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again, out) {
		t.Fatalf("SyncNSGo is not idempotent:\n%s\nthen:\n%s", out, again)
	}
}

func TestSyncNSGoRemovesFieldsTheProjectLeavesEmpty(t *testing.T) {
	f := project.MustParse([]byte("version: 2\nname: Starter\nid: dev.example.starter\nappVersion: 1.0.0\nwindow: {width: 480, height: 640}\n"))
	out, err := f.SyncNSGo([]byte("name: Old\nappearance: dark\nbuild:\n  output: dist\n  targets: [web]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "name: Starter\nid: dev.example.starter\nversion: 1.0.0\n"; string(out) != want {
		t.Fatalf("SyncNSGo = %q, want %q", out, want)
	}
	kept, err := f.SyncNSGo([]byte("build:\n  open: true\n  output: dist\n"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "build:\n  open: true\nname: Starter\nid: dev.example.starter\nversion: 1.0.0\n"; string(kept) != want {
		t.Fatalf("SyncNSGo = %q, want %q", kept, want)
	}
}

func TestSyncNSGoWritesANewFile(t *testing.T) {
	f := project.MustParse(readGolden(t))
	out, err := f.SyncNSGo(nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "name: Cave Run\nid: dev.nsgo.game.examples.caverun\nversion: 0.1.0\nappearance: dark\nbuild:\n  output: dist\n  targets: [windows_x64, web]\n"
	if string(out) != want {
		t.Fatalf("SyncNSGo(nil) = %q, want %q", out, want)
	}
}

func TestSyncNSGoKeepsAppleOnlyTargetsWhenNoPortableTargetsExist(t *testing.T) {
	f := project.MustParse([]byte("version: 2\nname: Apple Only\nid: dev.example.appleonly\nappVersion: 1.0.0\nwindow: {width: 480, height: 640}\nexport:\n  output: dist\n  presets:\n    - platform: macos\n      targets: [macos_arm64]\n    - platform: ios\n      targets: [ios]\n"))
	if got := f.PortableBuildTargets(); len(got) != 0 {
		t.Fatalf("PortableBuildTargets = %v, want empty", got)
	}
	out, err := f.SyncNSGo(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "targets: [macos_arm64, ios]\n") {
		t.Fatalf("SyncNSGo(nil) = %q, want apple-only fallback targets", out)
	}
	if err := f.CheckNSGo(out); err != nil {
		t.Fatalf("CheckNSGo: %v", err)
	}
}

func TestSyncNSGoRefusesMalformedFiles(t *testing.T) {
	f := project.MustParse(readGolden(t))
	for _, src := range []string{"- a\n- b\n", "build: [web]\n", "name: [\n"} {
		if _, err := f.SyncNSGo([]byte(src)); err == nil {
			t.Fatalf("SyncNSGo accepted %q", src)
		}
	}
	if err := f.CheckNSGo([]byte("name: [\n")); err == nil {
		t.Fatal("CheckNSGo accepted malformed YAML")
	}
	if _, err := (&project.File{}).SyncNSGo(nil); err == nil {
		t.Fatal("SyncNSGo of an invalid File succeeded")
	}
	if err := (&project.File{}).CheckNSGo(nil); err == nil {
		t.Fatal("CheckNSGo of an invalid File succeeded")
	}
}

func TestSyncNSGoTreatsAnEmptyBuildAsMissing(t *testing.T) {
	src := []byte("name: Old\nbuild:\n")
	minimal := project.MustParse([]byte("version: 2\nname: G\nid: dev.example.g\nappVersion: '1'\nwindow: {width: 1, height: 1}\n"))
	out, err := minimal.SyncNSGo(src)
	if err != nil {
		t.Fatalf("SyncNSGo without export: %v", err)
	}
	if want := "name: G\nid: dev.example.g\nversion: \"1\"\n"; string(out) != want {
		t.Fatalf("SyncNSGo without export = %q, want %q", out, want)
	}
	f := project.MustParse(readGolden(t))
	out, err = f.SyncNSGo(src)
	if err != nil {
		t.Fatalf("SyncNSGo with export: %v", err)
	}
	if err := f.CheckNSGo(out); err != nil {
		t.Fatalf("CheckNSGo after SyncNSGo: %v\n%s", err, out)
	}
	if err := minimal.CheckNSGo([]byte("name: G\nid: dev.example.g\nversion: \"1\"\nbuild:\n")); err != nil {
		t.Fatalf("CheckNSGo with an empty build: %v", err)
	}
}

func TestSetNSGoMiniProgramAppIDKeepsTheRest(t *testing.T) {
	out, err := project.SetNSGoMiniProgramAppID([]byte(templateNSGo), "wechat", "wxd678efh567hg6787")
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, want := range []string{"# A comment above dev.", "targets: [macos_arm64, web] # what to build", "miniprogram:\n  appid:\n    wechat: wxd678efh567hg6787\n"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	out, err = project.SetNSGoMiniProgramAppID(out, "douyin", "tt07e3715e98c9aac0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "    wechat: wxd678efh567hg6787\n    douyin: tt07e3715e98c9aac0\n") {
		t.Fatalf("second AppID not added beside the first:\n%s", out)
	}
	again, err := project.SetNSGoMiniProgramAppID(out, "douyin", "tt07e3715e98c9aac0")
	if err != nil || !bytes.Equal(again, out) {
		t.Fatalf("setting the same AppID again changed the file (%v):\n%s", err, again)
	}
	out, err = project.SetNSGoMiniProgramAppID(out, "wechat", "")
	if err != nil {
		t.Fatal(err)
	}
	out, err = project.SetNSGoMiniProgramAppID(out, "douyin", "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "miniprogram") {
		t.Fatalf("clearing every AppID should remove the section:\n%s", out)
	}
}

func TestSetNSGoMiniProgramAppIDRefusesBadInput(t *testing.T) {
	if _, err := project.SetNSGoMiniProgramAppID(nil, "steam", "x"); err == nil {
		t.Fatal("unknown mini program platform accepted")
	}
	if _, err := project.SetNSGoMiniProgramAppID([]byte("miniprogram: [a]\n"), "wechat", "wxd678efh567hg6787"); err == nil {
		t.Fatal("a miniprogram list was overwritten")
	}
	if _, err := project.SetNSGoMiniProgramAppID([]byte("miniprogram:\n  appid: wx1\n"), "wechat", "wxd678efh567hg6787"); err == nil {
		t.Fatal("a scalar miniprogram.appid was overwritten")
	}
	out, err := project.SetNSGoMiniProgramAppID(nil, "wechat", "wxd678efh567hg6787")
	if err != nil || string(out) != "miniprogram:\n  appid:\n    wechat: wxd678efh567hg6787\n" {
		t.Fatalf("new file = %q, %v", out, err)
	}
}
