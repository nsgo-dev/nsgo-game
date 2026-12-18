package editorcmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
)

// BuildInfoVersion is the version of the JSON build info file -build-hook reads (MarshalBuildInfo, ParseBuildInfo).
const BuildInfoVersion = 1

// buildInfoFile is the JSON build info file game release writes for -build-hook -build-info, in this field order.
type buildInfoFile struct {
	Version    int      `json:"version"`
	ProjectDir string   `json:"projectDir"`
	Platform   string   `json:"platform,omitempty"`
	Targets    []string `json:"targets"`
	OutputDir  string   `json:"outputDir"`
	Channel    string   `json:"channel,omitempty"`
	DryRun     bool     `json:"dryRun,omitempty"`
}

// MarshalBuildInfo encodes b as the JSON build info file an editor command's -build-info flag reads: version BuildInfoVersion, then b's fields in a fixed order, indented, ending in a newline.
func MarshalBuildInfo(b editor.BuildInfo) ([]byte, error) {
	f := buildInfoFile{
		Version:    BuildInfoVersion,
		ProjectDir: b.ProjectDir,
		Platform:   b.Platform,
		Targets:    slices.Clone(b.Targets),
		OutputDir:  b.OutputDir,
		Channel:    b.Channel,
		DryRun:     b.DryRun,
	}
	if f.Targets == nil {
		f.Targets = []string{}
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// ParseBuildInfo decodes a JSON build info file, refusing unknown fields, trailing data, a version other than BuildInfoVersion, and a projectDir or outputDir that is missing or not absolute.
func ParseBuildInfo(data []byte) (editor.BuildInfo, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var f buildInfoFile
	if err := dec.Decode(&f); err != nil {
		return editor.BuildInfo{}, fmt.Errorf("build info: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return editor.BuildInfo{}, errors.New("build info: unexpected data after the JSON object")
	}
	if f.Version != BuildInfoVersion {
		return editor.BuildInfo{}, fmt.Errorf("build info: unsupported version %d (want %d)", f.Version, BuildInfoVersion)
	}
	if f.ProjectDir == "" || !filepath.IsAbs(f.ProjectDir) {
		return editor.BuildInfo{}, fmt.Errorf("build info: projectDir %q must be an absolute directory", f.ProjectDir)
	}
	if f.OutputDir == "" || !filepath.IsAbs(f.OutputDir) {
		return editor.BuildInfo{}, fmt.Errorf("build info: outputDir %q must be an absolute directory", f.OutputDir)
	}
	return editor.BuildInfo{
		ProjectDir: f.ProjectDir,
		Platform:   f.Platform,
		Targets:    f.Targets,
		OutputDir:  f.OutputDir,
		Channel:    f.Channel,
		DryRun:     f.DryRun,
	}, nil
}

// runBuildHooks is -build-hook phase -build-info infoPath: it builds the editor with New, opens the project the build info names, and runs phase's build hooks of the plugins that are on, after listing them on stdout, without opening a window. A listed plugin that is not on is reported on stderr, and refused when opts.RequirePlugins is set.
func runBuildHooks(phase editor.BuildHookPhase, infoPath string, opts Options, stdout, stderr io.Writer) error {
	data, err := os.ReadFile(infoPath)
	if err != nil {
		return err
	}
	info, err := ParseBuildInfo(data)
	if err != nil {
		return fmt.Errorf("%s: %w", infoPath, err)
	}
	ed, err := New(opts)
	if err != nil {
		return err
	}
	defer func() { _ = ed.Close() }()
	if err := ed.OpenProject(info.ProjectDir); err != nil {
		return fmt.Errorf("open %s: %w", info.ProjectDir, err)
	}
	if problems := ed.PluginProblems(); opts.RequirePlugins && len(problems) > 0 {
		parts := make([]string, len(problems))
		for i, p := range problems {
			parts[i] = p.String()
		}
		return fmt.Errorf("%s has editor plugin problems: %s", ed.ProjectPath, strings.Join(parts, "; "))
	}
	if ed.Project != nil {
		for _, p := range ed.Project.Plugins {
			if !ed.PluginEnabled(p.Name) {
				fmt.Fprintf(stderr, "editor: warning: plugin %s is not on in this editor, so its build hooks do not run\n", p.Name)
			}
		}
	}
	label := "build hooks " + phase.String()
	if info.DryRun {
		label += " (dry run)"
	}
	names := ed.BuildHookPlugins(phase)
	if len(names) == 0 {
		fmt.Fprintf(stdout, "%s: none\n", label)
		return nil
	}
	fmt.Fprintf(stdout, "%s: %s\n", label, strings.Join(names, ", "))
	_, err = ed.RunBuildHooks(context.Background(), phase, info)
	return err
}
