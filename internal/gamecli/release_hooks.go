package gamecli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/internal/releaseplan"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd"
)

// releaseHooks runs the editor plugins' build hooks around game release's builds through the project's own editor command, as game release cannot call the Go functions of plugins it does not link.
type releaseHooks struct {
	a    *app
	dir  string
	run  []string
	info func(pb releaseplan.PresetBuild) editor.BuildInfo
}

// newReleaseHooks returns the hooks runner for the project in dir, or nil when game.yaml lists no plugins, or, with a note on stderr, when the project has no editor command of its own to run them with.
func newReleaseHooks(a *app, dir, channel string, dryRun bool) (*releaseHooks, error) {
	names, err := releasePluginNames(dir)
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, nil
	}
	run, ok, err := projectEditor(dir)
	if err != nil {
		return nil, err
	}
	if !ok {
		fmt.Fprintf(a.stderr, "release: note: skipped the build hooks of plugins %s, as the project has no editor command to run them; run `game generate editor`\n", strings.Join(names, ", "))
		return nil, nil
	}
	return &releaseHooks{
		a:   a,
		dir: dir,
		run: run,
		info: func(pb releaseplan.PresetBuild) editor.BuildInfo {
			return editor.BuildInfo{
				ProjectDir: dir,
				Platform:   buildPlatform(pb),
				Targets:    slices.Clone(pb.Targets),
				OutputDir:  pb.OutputDir,
				Channel:    channel,
				DryRun:     dryRun,
			}
		},
	}, nil
}

// buildPlatform is the platform of pb: its preset's, or the one platform all its targets belong to, or empty for a build of several.
func buildPlatform(pb releaseplan.PresetBuild) string {
	if pb.Platform != "" {
		return pb.Platform
	}
	platform := ""
	for _, t := range pb.Targets {
		p := releaseplan.PlatformOf(t)
		if platform != "" && p != platform {
			return ""
		}
		platform = p
	}
	return platform
}

// releasePluginNames returns the names of the plugins game.yaml in dir lists, under plugins: or, in a version 1 file, editor.plugins, in order; a project without game.yaml lists none.
func releasePluginNames(dir string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(dir, gameFileName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var head struct {
		Plugins []struct {
			Name string `yaml:"name"`
		} `yaml:"plugins"`
		Editor struct {
			Plugins []string `yaml:"plugins"`
		} `yaml:"editor"`
	}
	if err := yaml.Unmarshal(data, &head); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, gameFileName), err)
	}
	names := slices.Clone(head.Editor.Plugins)
	for _, p := range head.Plugins {
		names = append(names, p.Name)
	}
	return names, nil
}

// runPhase runs phase's build hooks for pb with the project's editor command, passing the build on in a temporary JSON build info file (editorcmd.MarshalBuildInfo); the command lists the hooks it runs on stdout, and a hook's error names its plugin.
func (h *releaseHooks) runPhase(phase editor.BuildHookPhase, pb releaseplan.PresetBuild) error {
	if h == nil {
		return nil
	}
	data, err := editorcmd.MarshalBuildInfo(h.info(pb))
	if err != nil {
		return err
	}
	f, err := os.CreateTemp("", "game-build-info-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	cmd := append(slices.Clone(h.run), "-build-hook", phase.String(), "-build-info", f.Name())
	if err := h.a.goRun(h.dir, cmd, h.a.stdout, h.a.stderr); err != nil {
		return fmt.Errorf("plugin build hooks %s (go %s in %s): %w", phase, strings.Join(h.run, " "), h.dir, err)
	}
	return nil
}
