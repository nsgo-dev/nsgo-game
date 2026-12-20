package project

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/targets"
	"go.yaml.in/yaml/v3"
)

// NSGoSettings is the part of an nsgo.yaml that more than one game tool reads: the app's name, id and version, its dev target and its build output and targets. Every value is trimmed.
type NSGoSettings struct {
	// Name is name, the app's display name.
	Name string
	// ID is id, the app's bundle or package id.
	ID string
	// Version is version, the app's marketing version.
	Version string
	// Dev is dev.target as written; DevTarget applies NSGo's default.
	Dev string
	// BuildOutput is build.output, the directory nsgo build writes to; empty is NSGo's default.
	BuildOutput string
	// BuildTargets is build.targets without empty entries; nil when it lists none.
	BuildTargets []string
}

// DevTarget returns the target nsgo dev runs when given no -target: dev.target, or native when it names none.
func (s NSGoSettings) DevTarget() string {
	if s.Dev == "" {
		return "native"
	}
	return s.Dev
}

// ParseNSGoSettings reads the NSGoSettings fields from an nsgo.yaml's bytes. It ignores every other key and does not check values: nsgo validates its own file strictly when it runs, and the game tool may be built against an older NSGo than the project uses.
func ParseNSGoSettings(data []byte) (NSGoSettings, error) {
	var file struct {
		Name    string `yaml:"name"`
		ID      string `yaml:"id"`
		Version string `yaml:"version"`
		Dev     struct {
			Target string `yaml:"target"`
		} `yaml:"dev"`
		Build struct {
			Output  string   `yaml:"output"`
			Targets []string `yaml:"targets"`
		} `yaml:"build"`
	}
	if err := yaml.Unmarshal(data, &file); err != nil {
		return NSGoSettings{}, err
	}
	s := NSGoSettings{
		Name:        strings.TrimSpace(file.Name),
		ID:          strings.TrimSpace(file.ID),
		Version:     strings.TrimSpace(file.Version),
		Dev:         strings.TrimSpace(file.Dev.Target),
		BuildOutput: strings.TrimSpace(file.Build.Output),
	}
	for _, t := range file.Build.Targets {
		if t = strings.TrimSpace(t); t != "" {
			s.BuildTargets = append(s.BuildTargets, t)
		}
	}
	return s, nil
}

// ReadNSGoSettings reads dir's nsgo.yaml with ParseNSGoSettings. A missing file returns an error wrapping fs.ErrNotExist.
func ReadNSGoSettings(dir string) (NSGoSettings, error) {
	path := filepath.Join(dir, NSGoFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		return NSGoSettings{}, err
	}
	s, err := ParseNSGoSettings(data)
	if err != nil {
		return NSGoSettings{}, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

// devTargets mirror the targets NSGo v0.7.0's nsgo dev -target accepts besides the mini programs and mini games (its flag help in cmd/nsgo/flags.go), since NSGo exports no list of them (https://github.com/nsgo-dev/nsgo/issues/5189).
var devTargets = []string{"native", "tui", "web", "ios", "ios_simulator", "tvos", "tvos_simulator", "watchos", "watchos_simulator", "android"}

// ValidDevTarget reports whether nsgo dev -target accepts target: native, tui, web, the Apple device and simulator targets, android, or a mini program or mini game target nsgo build accepts.
func ValidDevTarget(target string) bool {
	if slices.Contains(devTargets, target) {
		return true
	}
	p := platformOf(target)
	return (p == "miniprogram" || p == "minigame") && slices.Contains(targets.Names(), target)
}
