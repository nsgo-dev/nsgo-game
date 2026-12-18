package gamecli

import (
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver/loadtest"
)

func TestLoadtestCheckValidAndInvalid(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "loadtest.yaml")
	if err := loadtest.SaveFile(cfgPath, loadtest.Config{
		Version:  loadtest.ConfigVersion,
		Target:   "ws://127.0.0.1:8443/game",
		Clients:  16,
		RampUp:   time.Second,
		Duration: 5 * time.Second,
		Script:   "arena",
	}); err != nil {
		t.Fatal(err)
	}

	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"loadtest", "check", cfgPath}, a); code != 0 {
		t.Fatalf("loadtest check exit %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	if !strings.Contains(stdout.String(), "is valid (16 clients, script arena") {
		t.Fatalf("stdout = %q", stdout.String())
	}

	badPath := filepath.Join(dir, "bad.yaml")
	if err := loadtest.SaveFile(cfgPath, loadtest.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"loadtest", "check", badPath}, a); code != 1 {
		t.Fatalf("missing config exit %d, want 1 (stderr: %s)", code, stderr)
	}
}

func TestLoadtestRunInvokesProjectCommand(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "loadtest.yaml")
	outPath := filepath.Join(dir, "out", "report.yaml")
	if err := loadtest.SaveFile(cfgPath, loadtest.Config{
		Version:  loadtest.ConfigVersion,
		Target:   "ws://127.0.0.1:8443/game",
		Clients:  16,
		RampUp:   500 * time.Millisecond,
		Duration: 2 * time.Second,
		Script:   "arena",
	}); err != nil {
		t.Fatal(err)
	}

	var gotDir string
	var gotArgs []string
	a, stdout, stderr := newTestApp(t)
	a.goRun = func(runDir string, args []string, w, _ io.Writer) error {
		gotDir = runDir
		gotArgs = slices.Clone(args)
		_, _ = io.WriteString(w, "loadtest arena ok\n")
		return nil
	}

	code := run([]string{
		"loadtest", "run",
		"-dir", dir,
		"-out", outPath,
		"-target", "ws://127.0.0.1:18443/game",
		"-clients", "32",
		"-duration", "3s",
		"-ramp-up", "0s",
		cfgPath,
	}, a)
	if code != 0 {
		t.Fatalf("loadtest run exit %d\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	if gotDir != dir {
		t.Fatalf("goRun dir = %q, want %q", gotDir, dir)
	}
	absCfg, _ := filepath.Abs(cfgPath)
	absOut, _ := filepath.Abs(outPath)
	wantArgs := []string{
		"run", "./cmd/loadtest",
		"-config", absCfg,
		"-out", absOut,
		"-target", "ws://127.0.0.1:18443/game",
		"-clients", "32",
		"-duration", "3s",
		"-ramp-up", "0s",
	}
	if !slices.Equal(gotArgs, wantArgs) {
		t.Fatalf("goRun args = %v\nwant:        %v", gotArgs, wantArgs)
	}
}

func TestLoadtestUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"loadtest"},
		{"loadtest", "unknown"},
		{"loadtest", "run", "a.yaml", "b.yaml"},
		{"loadtest", "-clients", "-1", "check"},
		{"loadtest", "-duration", "-1s", "check"},
		{"loadtest", "-ramp-up", "-1s", "check"},
		{"loadtest", "-cmd", "", "check"},
	} {
		a, _, stderr := newTestApp(t)
		if code := run(args, a); code != 2 {
			t.Errorf("%v exit %d, want 2 (stderr: %s)", args, code, stderr)
		}
	}
}
