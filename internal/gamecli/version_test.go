package gamecli

import (
	"encoding/json"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
)

func testBuildInfo() *debug.BuildInfo {
	return &debug.BuildInfo{
		Path:      "github.com/nsgo-dev/nsgo-game/cmd/game",
		GoVersion: "go1.27.3",
		Main:      debug.Module{Path: gameModule, Version: "v0.4.0"},
		Deps:      []*debug.Module{{Path: "github.com/nsgo-dev/nsgo", Version: "v0.3.4"}},
		Settings:  []debug.BuildSetting{{Key: "vcs.revision", Value: "0123456789abcdef"}, {Key: "vcs.modified", Value: "true"}},
	}
}

func TestVersionCommandTextAndAlias(t *testing.T) {
	for _, args := range [][]string{{"version"}, {"-version"}} {
		a, stdout, stderr := newTestApp(t)
		a.readBuildInfo = func() (*debug.BuildInfo, bool) { return testBuildInfo(), true }
		if code := run(args, a); code != 0 {
			t.Fatalf("%v exit %d, stderr %q", args, code, stderr.String())
		}
		got := stdout.String()
		for _, want := range []string{"game v0.4.0 (github.com/nsgo-dev/nsgo-game) revision 0123456789abcdef +dirty\n", "nsgo v0.3.4 (github.com/nsgo-dev/nsgo)\n", "go go1.27.3"} {
			if !strings.Contains(got, want) {
				t.Errorf("%v output %q does not contain %q", args, got, want)
			}
		}
	}
}

func TestVersionCommandJSON(t *testing.T) {
	a, stdout, stderr := newTestApp(t)
	a.readBuildInfo = func() (*debug.BuildInfo, bool) { return testBuildInfo(), true }
	if code := run([]string{"version", "-json"}, a); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
	var got versionReport
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Modules) != 2 || got.Modules[0].Version != "v0.4.0" || !got.Modules[0].Dirty || got.Modules[1].Name != "nsgo" || got.Modules[1].Dirty || got.Modules[1].Revision != "" {
		t.Fatalf("report = %+v", got)
	}
}

func TestVersionReportForMissingBuildInfo(t *testing.T) {
	got := makeVersionReport(nil)
	if len(got.Modules) != 0 || got.Go == "" || got.OS == "" || got.Arch == "" {
		t.Fatalf("report = %+v", got)
	}
}

func TestVersionReportForReplacedModules(t *testing.T) {
	info := testBuildInfo()
	info.Main.Version = ""
	info.Main.Replace = &debug.Module{Path: "/checkout/game"}
	info.Deps[0].Version = ""
	info.Deps[0].Replace = &debug.Module{Path: "/checkout/nsgo"}
	got := makeVersionReport(info)
	if got.Modules[0].Version != "(devel)" || got.Modules[1].Version != "(devel)" {
		t.Fatalf("report = %+v", got)
	}
}

// A project's go tool game runs with the project as the main module and game as a dependency; the VCS settings are the project's and must not be reported as game's.
func TestVersionReportForGoToolDependency(t *testing.T) {
	info := &debug.BuildInfo{
		Path:      "github.com/nsgo-dev/nsgo-game/cmd/game",
		GoVersion: "go1.27.3",
		Main:      debug.Module{Path: "example.com/mygame", Version: "(devel)"},
		Deps:      []*debug.Module{{Path: gameModule, Version: "v0.4.0"}, {Path: "github.com/nsgo-dev/nsgo", Version: "v0.3.4"}},
		Settings:  []debug.BuildSetting{{Key: "vcs.revision", Value: "fedcba9876543210"}, {Key: "vcs.modified", Value: "true"}},
	}
	got := makeVersionReport(info)
	want := []versionModule{{Name: "game", Module: gameModule, Version: "v0.4.0"}, {Name: "nsgo", Module: "github.com/nsgo-dev/nsgo", Version: "v0.3.4"}}
	if !slices.Equal(got.Modules, want) {
		t.Fatalf("modules = %+v, want %+v", got.Modules, want)
	}
}

// A binary built from a fork's own cmd/game reports the fork's main module as game.
func TestVersionReportForForkMainModule(t *testing.T) {
	info := &debug.BuildInfo{
		Path:     "example.com/fork/game/cmd/game",
		Main:     debug.Module{Path: "example.com/fork/game", Version: "(devel)"},
		Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "0123"}},
	}
	got := makeVersionReport(info)
	if len(got.Modules) != 1 || got.Modules[0].Name != "game" || got.Modules[0].Version != "(devel)" || got.Modules[0].Revision != "0123" {
		t.Fatalf("modules = %+v", got.Modules)
	}
}
