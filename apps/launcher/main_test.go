package main

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestLauncherArgs(t *testing.T) {
	got := launcherArgs([]string{"-psn_0_12345", "-view", "engine"})
	want := []string{"launcher", "-view", "engine"}
	if !slices.Equal(got, want) {
		t.Fatalf("launcherArgs = %v, want %v", got, want)
	}

	gotEmpty := launcherArgs(nil)
	wantEmpty := []string{"launcher"}
	if !slices.Equal(gotEmpty, wantEmpty) {
		t.Fatalf("launcherArgs(nil) = %v, want %v", gotEmpty, wantEmpty)
	}
}

func TestLauncherBinaryBuildsAndShowsHelp(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "nsgo-game-launcher")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build ./apps/launcher: %v\n%s", err, out)
	}
	out, err := exec.Command(bin, "-help").CombinedOutput()
	if err != nil {
		t.Fatalf("launcher -help: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "usage: game launcher") {
		t.Errorf("launcher -help output = %q, want usage line", out)
	}
}
