package gamecli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/nsgo-dev/nsgo-game/internal/releaseplan"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

type doctorFinding struct {
	Severity string `json:"severity"`
	File     string `json:"file,omitempty"`
	Message  string `json:"message"`
	Fix      string `json:"fix,omitempty"`
}

var doctorGoList = listDoctorModule

var doctorCommand = &command{name: "doctor", args: "[dir]", summary: "Check a project module, game.yaml and nsgo.yaml before building or releasing", define: defineDoctor, complete: map[string]completion{"": filePaths}}

func defineDoctor(a *app, fs *flag.FlagSet) func() error {
	jsonOut := fs.Bool("json", false, "write findings as JSON")
	return func() error {
		dir := "."
		if fs.NArg() > 1 {
			return usagef("expected at most one directory")
		}
		if fs.NArg() == 1 {
			dir = fs.Arg(0)
		}
		findings := doctor(dir)
		if *jsonOut {
			enc := json.NewEncoder(a.stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(findings); err != nil {
				return err
			}
		} else {
			for _, f := range findings {
				loc := f.File
				if loc != "" {
					loc += ": "
				}
				fmt.Fprintf(a.stdout, "%s%s: %s", loc, f.Severity, f.Message)
				if f.Fix != "" {
					fmt.Fprintf(a.stdout, "; fix: %s", f.Fix)
				}
				fmt.Fprintln(a.stdout)
			}
		}
		for _, f := range findings {
			if f.Severity == "error" {
				return errors.New("project needs attention")
			}
		}
		if !*jsonOut && len(findings) == 0 {
			fmt.Fprintln(a.stdout, "doctor: no problems")
		}
		return nil
	}
}

// movedGameModule is the game module's path before 0.7.0, which projects created earlier still require.
const movedGameModule = "github.com/nsgo-dev/game"

// moveGameModuleFix says how a project on movedGameModule moves to gameModule.
const moveGameModuleFix = "replace " + movedGameModule + " with " + gameModule + " in go.mod and every import, then run go mod tidy"

func doctor(dir string) []doctorFinding {
	out := make([]doctorFinding, 0)
	add := func(sev, file, msg, fix string) { out = append(out, doctorFinding{sev, file, msg, fix}) }
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		add("error", "go.mod", "cannot read module file", "run doctor in a Go module")
		return out
	}
	mod, err := modfile.Parse(filepath.Join(dir, "go.mod"), data, nil)
	if err != nil {
		add("error", "go.mod", fmt.Sprintf("cannot parse module file: %v", err), "fix the go.mod syntax")
		return out
	}
	hasGameTool, hasNSGoTool, hasMovedGameTool := false, false, false
	for _, tool := range mod.Tool {
		switch tool.Path {
		case gameTool:
			hasGameTool = true
		case movedGameModule + "/cmd/game":
			hasMovedGameTool = true
		case "github.com/nsgo-dev/nsgo/cmd/nsgo":
			hasNSGoTool = true
		}
	}
	if hasMovedGameTool && !hasGameTool {
		add("error", "go.mod", "the game tool is declared under its old path "+movedGameModule+"/cmd/game", moveGameModuleFix)
	} else if !hasGameTool {
		add("error", "go.mod", "the game tool is not declared", "run go get -tool "+gameTool)
	}
	if !hasNSGoTool {
		add("error", "go.mod", "the nsgo tool is not declared", "run go get -tool github.com/nsgo-dev/nsgo/cmd/nsgo")
	}
	hasGameModule, hasNSGoModule, hasMovedGameModule := false, false, false
	for _, req := range mod.Require {
		switch req.Mod.Path {
		case gameModule:
			hasGameModule = true
		case movedGameModule:
			hasMovedGameModule = true
		case "github.com/nsgo-dev/nsgo":
			hasNSGoModule = true
		}
	}
	if hasMovedGameModule && !hasGameModule {
		add("error", "go.mod", "the game module is required under its old path "+movedGameModule, moveGameModuleFix)
	} else if !hasGameModule {
		add("error", "go.mod", "the game module is not required", "run go get "+gameModule)
	} else if version, err := doctorGoList(dir, gameModule); err != nil {
		add("error", "go.mod", fmt.Sprintf("the game module cannot be resolved: %v", err), "run go mod download and check the pinned version")
	} else if strings.TrimSpace(version) == "" {
		add("error", "go.mod", "the game module has no resolved version", "pin "+gameModule+" in go.mod")
	}
	if !hasNSGoModule {
		add("error", "go.mod", "the NSGo module is not required", "run go get -tool github.com/nsgo-dev/nsgo/cmd/nsgo")
	} else if version, err := doctorGoList(dir, "github.com/nsgo-dev/nsgo"); err != nil {
		add("error", "go.mod", fmt.Sprintf("the NSGo module cannot be resolved: %v", err), "run go mod download and check the pinned version")
	} else if strings.TrimSpace(version) == "" {
		add("error", "go.mod", "the NSGo module has no resolved version", "pin github.com/nsgo-dev/nsgo in go.mod")
	}
	f, err := project.Check(os.DirFS(dir))
	if err != nil {
		add("error", "game.yaml", err.Error(), "run game project check and game project sync")
	}
	if f == nil {
		return out
	}
	nsgoPath := filepath.Join(dir, project.NSGoFileName)
	nsgoData, nsgoErr := os.ReadFile(nsgoPath)
	if nsgoErr != nil {
		add("error", project.NSGoFileName, "cannot read nsgo.yaml", "run game project sync")
	} else if err := f.CheckNSGo(nsgoData); err != nil {
		add("error", project.NSGoFileName, err.Error(), "run game project sync")
	}
	if strings.HasPrefix(f.ID, "dev.nsgo.") {
		add("warning", "game.yaml", fmt.Sprintf("app ID %q is a default dev.nsgo ID", f.ID), "set a release application ID")
	}
	if f.Export == nil || len(f.Export.Presets) == 0 {
		add("note", "game.yaml", "no export presets are declared", "add export.presets before making a release")
	} else {
		addReleaseFindings(&out, dir, f)
	}
	return out
}

func listDoctorModule(dir, module string) (string, error) {
	cmd := exec.Command("go", "-C", dir, "list", "-m", "-f", "{{.Version}}", module)
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok && len(exit.Stderr) > 0 {
			return "", fmt.Errorf("%s", strings.TrimSpace(string(exit.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func addReleaseFindings(out *[]doctorFinding, dir string, f *project.File) {
	add := func(sev, file, msg, fix string) {
		*out = append(*out, doctorFinding{Severity: sev, File: file, Message: msg, Fix: fix})
	}
	needsAppleReadiness := false
	for _, target := range f.BuildTargets() {
		platform := releaseplan.PlatformOf(target)
		switch platform {
		case "macos":
			if runtime.GOOS != "darwin" {
				add("warning", "game.yaml", fmt.Sprintf("release target %q needs macOS", target), "run game doctor and game release on macOS")
			}
		case "ios", "tvos", "watchos":
			needsAppleReadiness = true
			if runtime.GOOS != "darwin" {
				add("warning", "game.yaml", fmt.Sprintf("release target %q needs macOS and Xcode", target), "run game doctor and game release on a Mac with Xcode")
			}
		}
	}
	if !needsAppleReadiness {
		return
	}
	for _, item := range releaseplan.EvaluateReadiness("ios", dir, f) {
		if item.Status == releaseplan.ReadinessOK {
			continue
		}
		severity := "warning"
		if item.Status == releaseplan.ReadinessFail {
			severity = "error"
		}
		fix := item.ActionLabel
		if fix == "" {
			fix = "review the release readiness settings"
		}
		add(severity, project.NSGoFileName, item.Detail, fix)
	}
}
