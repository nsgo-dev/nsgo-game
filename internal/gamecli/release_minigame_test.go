package gamecli

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/releaseplan"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

// TestReleaseHandsAMiniGamesSubpackagesToNSGo: game release builds a minigame preset's targets with its delivery's subpackages in nsgo.yaml's minigame.subpackages for the length of nsgo build, so NSGo lays them out before its size check, and puts nsgo.yaml back afterwards.
func TestReleaseHandsAMiniGamesSubpackagesToNSGo(t *testing.T) {
	dir := newGameDir(t, `version: 2
export:
  presets:
    - platform: minigame
      targets: [minigame_wechat, minigame_douyin]
      delivery:
        main: [boot]
        subpackages:
          chapter1: [level1]
`)
	for rel, body := range map[string]string{"resources/boot/logo.png": "boot", "resources/level1/map.tmj": "level"} {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	nsgoPath := filepath.Join(dir, project.NSGoFileName)
	before, err := os.ReadFile(nsgoPath)
	if err != nil {
		t.Fatal(err)
	}

	calls := recordNSGo(t, nil)
	var during []project.NSGoMiniGameSubpackage
	recording := runNSGo
	runNSGo = func(args, env []string, stdout, stderr io.Writer) error {
		data, err := os.ReadFile(nsgoPath)
		if err != nil {
			t.Error(err)
		}
		if during, err = project.NSGoMiniGameSubpackages(data); err != nil {
			t.Error(err)
		}
		return recording(args, env, stdout, stderr)
	}
	a, _, stderr := newTestApp(t)
	if code := run([]string{"release", dir}, a); code != 0 {
		t.Fatalf("exit %d (stderr: %s)", code, stderr)
	}
	if want := [][]string{{"-C", dir, "tool", "nsgo", "build", "-release", "-target", "minigame_wechat,minigame_douyin"}}; !reflect.DeepEqual(*calls, want) {
		t.Fatalf("ran %q, want %q", *calls, want)
	}
	if want := []project.NSGoMiniGameSubpackage{{Name: "chapter1", Resources: []string{"level1"}}}; !reflect.DeepEqual(during, want) {
		t.Fatalf("nsgo.yaml during nsgo build listed %+v, want %+v", during, want)
	}
	after, err := os.ReadFile(nsgoPath)
	if err != nil || string(after) != string(before) {
		t.Fatalf("nsgo.yaml after the release (%v):\n%s", err, after)
	}
	if !strings.Contains(stderr.String(), `target platform "minigame" is experimental`) || !strings.Contains(stderr.String(), "https://github.com/nsgo-dev/nsgo/issues/2671") {
		t.Fatalf("no experimental warning for minigame:\n%s", stderr)
	}
}

func TestReleaseRefusesAMiniGameTargetOnAnotherPlatform(t *testing.T) {
	dir := newGameDir(t, `version: 2
export:
  presets:
    - platform: miniprogram
      targets: [minigame_wechat]
`)
	recordNSGo(t, nil)
	a, _, stderr := newTestApp(t)
	if code := run([]string{"release", "-dry-run", dir}, a); code == 0 || !strings.Contains(stderr.String(), "minigame_wechat") {
		t.Fatalf("exit %d, stderr %s", code, stderr)
	}
	if got := targetsOf("minigame"); !reflect.DeepEqual(got, []string{"minigame_wechat", "minigame_douyin"}) {
		t.Fatalf("targetsOf(minigame) = %v", got)
	}
	if _, ok := releaseplan.ExperimentalInfoFor("minigame"); !ok {
		t.Fatal("minigame is not experimental")
	}
}
