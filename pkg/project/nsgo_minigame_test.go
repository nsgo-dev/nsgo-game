package project_test

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

func TestMiniGameIsAnExportPlatform(t *testing.T) {
	if !slices.Contains(project.Platforms, "minigame") {
		t.Fatalf("Platforms = %v, want minigame among them", project.Platforms)
	}
	if got, want := project.TargetsOf("minigame"), []string{"minigame_wechat", "minigame_douyin"}; !slices.Equal(got, want) {
		t.Fatalf("TargetsOf(minigame) = %v, want %v", got, want)
	}
	if !project.IsPortableTarget("minigame_wechat") {
		t.Fatal("minigame_wechat builds with plain Go on every host")
	}
}

func TestSetNSGoMiniGameSubpackagesWritesReadsAndRemoves(t *testing.T) {
	subs := []project.NSGoMiniGameSubpackage{
		{Name: "level1", Resources: []string{"level1"}},
		{Name: "music", Resources: []string{"music", "voice"}, Preload: true},
	}
	out, err := project.SetNSGoMiniGameSubpackages([]byte(templateNSGo), subs)
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, want := range []string{
		"# A comment above dev.",
		"targets: [macos_arm64, web] # what to build",
		"minigame:\n  subpackages:\n    - name: level1\n      resources: [level1]\n    - name: music\n      resources: [music, voice]\n      preload: true\n",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	got, err := project.NSGoMiniGameSubpackages(out)
	if err != nil || !reflect.DeepEqual(got, subs) {
		t.Fatalf("NSGoMiniGameSubpackages = %+v, %v, want %+v", got, err, subs)
	}
	again, err := project.SetNSGoMiniGameSubpackages(out, subs)
	if err != nil || !bytes.Equal(again, out) {
		t.Fatalf("writing the same subpackages again changed the file (%v):\n%s", err, again)
	}

	// Other minigame keys stay when the subpackages go; the section goes when nothing is left.
	withID, err := project.SetNSGoMiniGameAppID(out, "wechat", "wx0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	cleared, err := project.SetNSGoMiniGameSubpackages(withID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cleared), "subpackages") || !strings.Contains(string(cleared), "minigame:\n  appid:\n    wechat: wx0123456789abcdef\n") {
		t.Fatalf("clearing the subpackages should keep minigame.appid:\n%s", cleared)
	}
	none, err := project.SetNSGoMiniGameSubpackages(out, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(none), "minigame") {
		t.Fatalf("clearing the only minigame key should remove the section:\n%s", none)
	}
	untouched, err := project.SetNSGoMiniGameSubpackages([]byte(templateNSGo), nil)
	if err != nil || string(untouched) != templateNSGo {
		t.Fatalf("removing absent subpackages changed the file (%v):\n%s", err, untouched)
	}
}

func TestSetNSGoMiniGameSubpackagesRefusesBadInput(t *testing.T) {
	if _, err := project.SetNSGoMiniGameSubpackages(nil, []project.NSGoMiniGameSubpackage{{Name: "a"}}); err == nil {
		t.Fatal("a subpackage without resources was written")
	}
	if _, err := project.SetNSGoMiniGameSubpackages([]byte("minigame: [a]\n"), []project.NSGoMiniGameSubpackage{{Name: "a", Resources: []string{"a"}}}); err == nil {
		t.Fatal("a minigame list was overwritten")
	}
	if _, err := project.NSGoMiniGameSubpackages([]byte("minigame: [a]\n")); err == nil {
		t.Fatal("a minigame list was read as subpackages")
	}
}

func TestSetNSGoMiniGameAppIDKeepsTheRest(t *testing.T) {
	out, err := project.SetNSGoMiniGameAppID([]byte(templateNSGo+"miniprogram:\n  appid:\n    wechat: wxd678efh567hg6787\n"), "douyin", "tt07e3715e98c9aac0")
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	for _, want := range []string{"# A comment above dev.", "miniprogram:\n  appid:\n    wechat: wxd678efh567hg6787\n", "minigame:\n  appid:\n    douyin: tt07e3715e98c9aac0\n"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	out, err = project.SetNSGoMiniGameAppID(out, "douyin", "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "minigame") {
		t.Fatalf("clearing the only AppID should remove the section:\n%s", out)
	}
	if _, err := project.SetNSGoMiniGameAppID(nil, "qq", "x"); err == nil {
		t.Fatal("a platform with no mini game target was accepted")
	}
	if _, err := project.SetNSGoMiniGameAppID([]byte("minigame:\n  appid: wx1\n"), "wechat", "wxd678efh567hg6787"); err == nil {
		t.Fatal("a scalar minigame.appid was overwritten")
	}
}
