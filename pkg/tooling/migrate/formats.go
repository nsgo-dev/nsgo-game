package migrate

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"go.yaml.in/yaml/v3"
)

// ResolvePlugin returns the Go module path of the plugin a version 1 game.yaml names under editor.plugins; name is the game.yaml's name as passed to Registry.Migrate.
type ResolvePlugin func(name, plugin string) (string, error)

// Builtin returns a registry of the engine's formats that `game migrate` upgrades: Project, Scene, Cutscene, Replay, Screen, Tileset, Import, Source and Mod. resolve is passed to Project.
func Builtin(resolve ResolvePlugin) (*Registry, error) {
	return NewRegistry(
		Project(resolve),
		Scene(),
		Cutscene(),
		Replay(),
		Screen(),
		Tileset(),
		Import(),
		Source(),
		Mod(),
	)
}

func hasSuffix(name string, suffixes ...string) bool {
	lower := strings.ToLower(name)
	for _, s := range suffixes {
		if strings.HasSuffix(lower, s) {
			return true
		}
	}
	return false
}

// Scene is the scene file format of package sceneformat, in files named *.scene.yaml or *.scene.yml. Each version from 2 to 4 only added fields, so its steps change nothing but the version.
func Scene() Format {
	return Format{
		Name:    "scene",
		Match:   func(name string) bool { return hasSuffix(name, ".scene.yaml", ".scene.yml") },
		Current: sceneformat.CurrentVersion,
		Steps:   []Step{{From: 1, To: 2}, {From: 2, To: 3}, {From: 3, To: 4}},
		Canonical: func(data []byte) ([]byte, error) {
			doc, err := sceneformat.Parse(data)
			if err != nil {
				return nil, err
			}
			return sceneformat.Encode(doc)
		},
	}
}

// Cutscene is the cutscene file format of package cutscene, in files named *.cutscene.yaml or *.cutscene.yml. Version 2 only added timeline cutscenes, so a version 1 video cutscene changes nothing but its version.
func Cutscene() Format {
	return Format{
		Name:    "cutscene",
		Match:   func(name string) bool { return hasSuffix(name, ".cutscene.yaml", ".cutscene.yml") },
		Current: cutscene.CurrentVersion,
		Steps:   []Step{{From: 1, To: 2}},
		Canonical: func(data []byte) ([]byte, error) {
			c, err := cutscene.Parse(data)
			if err != nil {
				return nil, err
			}
			return cutscene.Encode(c)
		},
	}
}

// Project is the project file format of package project, in files named game.yaml. Its step from version 1 to 2 removes the editor section and lists each plugin named under editor.plugins in a top-level plugins list with the module resolve returns for it.
func Project(resolve ResolvePlugin) Format {
	return Format{
		Name:    "project",
		Match:   func(name string) bool { return path.Base(name) == project.FileName },
		Current: project.CurrentVersion,
		Steps: []Step{{From: 1, To: 2, Apply: func(f *File) error {
			return projectVersion1To2(f, resolve)
		}}},
		Canonical: func(data []byte) ([]byte, error) {
			p, err := project.Parse(data)
			if err != nil {
				return nil, err
			}
			return project.Encode(p)
		},
	}
}

func projectVersion1To2(f *File, resolve ResolvePlugin) error {
	if f.Get("plugins") != nil {
		return errors.New("game.yaml version 1 must not declare top-level plugins")
	}
	var plugins []string
	if ed := f.Get("editor"); ed != nil {
		if ed.Tag != "!!null" {
			var buf bytes.Buffer
			enc := yaml.NewEncoder(&buf)
			if err := enc.Encode(ed); err != nil {
				return fmt.Errorf("editor section: %w", err)
			}
			if err := enc.Close(); err != nil {
				return fmt.Errorf("editor section: %w", err)
			}
			var v1 project.EditorVersion1
			dec := yaml.NewDecoder(&buf)
			dec.KnownFields(true)
			if err := dec.Decode(&v1); err != nil {
				return fmt.Errorf("editor section: %w", err)
			}
			plugins = v1.Plugins
		}
		f.Delete("editor")
	}
	if len(plugins) == 0 {
		return nil
	}
	if resolve == nil {
		return errors.New("editor.plugins needs a plugin module resolver")
	}
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, name := range plugins {
		mod, err := resolve(f.Name, name)
		if err != nil {
			return fmt.Errorf("resolve module for plugin %q: %w", name, err)
		}
		seq.Content = append(seq.Content, &yaml.Node{
			Kind: yaml.MappingNode,
			Tag:  "!!map",
			Content: []*yaml.Node{
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: "name"},
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: name},
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: "module"},
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: mod},
			},
		})
	}
	f.Set("plugins", seq)
	return nil
}

const maxReplayUnpackBytes = 64 << 20

// Replay is the input recording format of package replay, in files named *.replay.yaml, *.replay.yml, or version 1 *.replay.json and *.replay.json.gz. Its step from version 1 to 2 converts the retired compact JSON form (with indexed actions and axes under events) into version 2 YAML (with named actions and axes under steps) and renames *.replay.json and *.replay.json.gz to *.replay.yaml.
func Replay() Format {
	return Format{
		Name: "replay",
		Match: func(name string) bool {
			return hasSuffix(name, ".replay.yaml", ".replay.yml", ".replay.json", ".replay.json.gz")
		},
		Current:     replay.FormatVersion,
		MinReadable: replay.FormatVersion,
		Unpack:      unpackReplay,
		TargetName:  replayTargetName,
		Steps:       []Step{{From: 1, To: 2, Apply: replayVersion1To2}},
		Canonical: func(data []byte) ([]byte, error) {
			rec, err := replay.Decode(data)
			if err != nil {
				return nil, err
			}
			return rec.Encode()
		},
	}
}

func unpackReplay(name string, data []byte) ([]byte, error) {
	isGzip := len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b
	if !hasSuffix(name, ".replay.json.gz") && !(hasSuffix(name, ".replay.json") && isGzip) {
		return data, nil
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("replay gzip: %w", err)
	}
	defer zr.Close()
	raw, err := io.ReadAll(io.LimitReader(zr, maxReplayUnpackBytes+1))
	if err != nil {
		return nil, fmt.Errorf("replay gzip: %w", err)
	}
	if len(raw) > maxReplayUnpackBytes {
		return nil, fmt.Errorf("replay gzip: decompressed recording exceeds %d bytes", maxReplayUnpackBytes)
	}
	return raw, nil
}

func replayTargetName(name string, _, to int) string {
	if to < replay.FormatVersion {
		return name
	}
	lower := strings.ToLower(name)
	for _, ext := range []string{".replay.json.gz", ".replay.json"} {
		if strings.HasSuffix(lower, ext) {
			return name[:len(name)-len(ext)] + ".replay.yaml"
		}
	}
	return name
}

type replayV1Doc struct {
	Version    int             `yaml:"version"`
	Seed       *uint64         `yaml:"seed"`
	Rate       int             `yaml:"rate"`
	Actions    []string        `yaml:"actions"`
	Axes       []string        `yaml:"axes"`
	TotalSteps *int            `yaml:"total_steps"`
	Events     []replayV1Event `yaml:"events"`
}

type replayV1Event struct {
	Step    *int           `yaml:"s"`
	Press   []int          `yaml:"p"`
	Release []int          `yaml:"r"`
	Axes    []replayV1Axis `yaml:"a"`
}

type replayV1Axis struct {
	Index *int     `yaml:"i"`
	Value *float64 `yaml:"v"`
}

func replayVersion1To2(f *File) error {
	raw, err := encodeNode(f.Root)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var v1 replayV1Doc
	if err := dec.Decode(&v1); err != nil {
		return err
	}
	if v1.Seed == nil {
		return errors.New("missing seed")
	}
	if v1.TotalSteps == nil {
		return errors.New("missing total_steps")
	}
	rec := &replay.Recording{
		Version:    replay.FormatVersion,
		Seed:       *v1.Seed,
		Rate:       v1.Rate,
		Actions:    v1.Actions,
		Axes:       v1.Axes,
		TotalSteps: *v1.TotalSteps,
	}
	if len(v1.Events) > 0 {
		rec.Events = make([]replay.StepEvent, len(v1.Events))
		for i, ev := range v1.Events {
			if ev.Step == nil {
				return fmt.Errorf("events[%d]: missing s (step)", i)
			}
			se := replay.StepEvent{
				Step:    *ev.Step,
				Press:   ev.Press,
				Release: ev.Release,
			}
			if len(ev.Axes) > 0 {
				se.Axes = make([]replay.AxisChange, len(ev.Axes))
				for j, ax := range ev.Axes {
					if ax.Index == nil {
						return fmt.Errorf("events[%d].a[%d]: missing i (axis index)", i, j)
					}
					if ax.Value == nil {
						return fmt.Errorf("events[%d].a[%d]: missing v (axis value)", i, j)
					}
					se.Axes[j] = replay.AxisChange{Index: *ax.Index, Value: *ax.Value}
				}
			}
			rec.Events[i] = se
		}
	}
	out, err := rec.Encode()
	if err != nil {
		return err
	}
	doc, err := decodeOne(out)
	if err != nil {
		return err
	}
	f.Root = doc.Content[0]
	return nil
}

// Screen is the UI screen layout format of package gameui, in files named *.screen.yaml or *.screen.yml. Version 2 only added optional reusable screen fragment fields, so its step changes nothing but the version.
func Screen() Format {
	return Format{
		Name:    "screen",
		Match:   func(name string) bool { return hasSuffix(name, ".screen.yaml", ".screen.yml") },
		Current: gameui.ScreenFormatVersion,
		Steps:   []Step{{From: 1, To: 2}},
		Canonical: func(data []byte) ([]byte, error) {
			doc, err := gameui.ParseScreen(data)
			if err != nil {
				return nil, err
			}
			return gameui.EncodeScreen(doc)
		},
	}
}

// Tileset is the YAML tileset format of package tilemap, in files named *.tileset.yaml or *.tileset.yml. Version 2 only added optional physics, navigation, custom data, scene tile and alternative fields, so its step changes nothing but the version.
func Tileset() Format {
	return Format{
		Name:    "tileset",
		Match:   func(name string) bool { return hasSuffix(name, ".tileset.yaml", ".tileset.yml") },
		Current: tilemap.TilesetCurrentVersion,
		Steps:   []Step{{From: 1, To: 2}},
		Canonical: func(data []byte) ([]byte, error) {
			doc, err := tilemap.ParseTileset(data)
			if err != nil {
				return nil, err
			}
			return tilemap.EncodeTileset(doc)
		},
	}
}

// Import is the asset import sidecar format of package importsettings, in files named *.import.yaml or *.import.yml. Version 2 only added the optional plugin importer section, so its step changes nothing but the version.
func Import() Format {
	return Format{
		Name:    "import",
		Match:   func(name string) bool { return hasSuffix(name, ".import.yaml", ".import.yml") },
		Current: importsettings.CurrentVersion,
		Steps:   []Step{{From: 1, To: 2}},
		Canonical: func(data []byte) ([]byte, error) {
			f, err := importsettings.Parse(data)
			if err != nil {
				return nil, err
			}
			return importsettings.Encode(f)
		},
	}
}

// Source is the generated asset provenance sidecar format of package importsettings, in files named *.source.yaml or *.source.yml. Its step from version 1 to 2 runs importsettings.MigrateAssetSource, normalizing covered file paths to clean slash-separated relative paths and validating the version 2 generator kind.
func Source() Format {
	return Format{
		Name:    "source",
		Match:   func(name string) bool { return hasSuffix(name, ".source.yaml", ".source.yml") },
		Current: importsettings.AssetSourceCurrentVersion,
		Steps:   []Step{{From: 1, To: 2, Apply: sourceVersion1To2}},
		Canonical: func(data []byte) ([]byte, error) {
			s, err := importsettings.ParseAssetSource(data)
			if err != nil {
				return nil, err
			}
			return importsettings.EncodeAssetSource(s)
		},
	}
}

func sourceVersion1To2(f *File) error {
	raw, err := encodeNode(f.Root)
	if err != nil {
		return err
	}
	src, err := importsettings.ParseAssetSource(raw)
	if err != nil {
		return err
	}
	migrated, err := importsettings.MigrateAssetSource(src)
	if err != nil {
		return err
	}
	out, err := importsettings.EncodeAssetSource(migrated)
	if err != nil {
		return err
	}
	doc, err := decodeOne(out)
	if err != nil {
		return err
	}
	f.Root = doc.Content[0]
	return nil
}

// Mod is the mod manifest format of package modding, in files named mod.yaml. Its schema version field is manifestVersion; version 2 only added optional target, dependency, platform and contribution fields, so its step changes nothing but manifestVersion.
func Mod() Format {
	return Format{
		Name:       "mod",
		Match:      func(name string) bool { return path.Base(name) == modding.ManifestFile },
		VersionKey: "manifestVersion",
		Current:    modding.ManifestVersion,
		Steps:      []Step{{From: 1, To: 2}},
		Canonical: func(data []byte) ([]byte, error) {
			m, err := modding.ParseManifest(data)
			if err != nil {
				return nil, err
			}
			return modding.EncodeManifest(m)
		},
	}
}

func encodeNode(n *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(n); err != nil {
		_ = enc.Close()
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
