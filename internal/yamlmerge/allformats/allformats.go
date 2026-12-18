// Package allformats registers all built-in NSGo canonical YAML format descriptors with
// internal/yamlmerge. Tooling packages (internal/gamecli and pkg/editor) blank-import this
// package so runtime game packages never depend on internal/yamlmerge or link unused merge
// drivers and YAML encoders into shipped binaries.
package allformats

import (
	"github.com/nsgo-dev/nsgo-game/internal/yamlmerge"
	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload"
)

func init() {
	Register()
}

// Register registers every built-in NSGo canonical YAML format descriptor with yamlmerge.
func Register() {
	yamlmerge.Register(yamlmerge.Format{
		Name:     "prefab",
		Priority: 20,
		Patterns: []string{"*.prefab.yaml", "*.prefab.yml"},
		MapItemPaths: []string{
			"components",
			"properties",
			"overrides",
			"layerOverrides",
			"tilemaps",
		},
		Lists: []yamlmerge.ListKeySpec{
			{Path: "components", Fields: []string{"type"}, AltFields: [][]string{{"name"}, {"id"}}, Label: "component"},
			{Path: "layers", Fields: []string{"name"}, Label: "layer"},
			{Path: "layers.*.objects", Fields: []string{"id"}, Label: "object"},
			{Path: "layers.*.objects.**.children", Fields: []string{"id"}, Label: "object"},
			{Path: "connections", Fields: []string{"from", "event", "to", "handler"}, Label: "connection"},
		},
	})

	yamlmerge.Register(yamlmerge.Format{
		Name:         "screen",
		Priority:     20,
		Patterns:     []string{"*.screen.yaml", "*.screen.yml"},
		MapItemPaths: []string{"animations"},
		Lists: []yamlmerge.ListKeySpec{
			{Path: "nodes", Fields: []string{"id"}, Label: "node"},
			{Path: "nodes.**.children", Fields: []string{"id"}, Label: "node"},
		},
		Canonicalize: func(data []byte) ([]byte, error) {
			doc, err := gameui.ParseScreen(data)
			if err != nil {
				return nil, err
			}
			return gameui.EncodeScreen(doc)
		},
	})

	yamlmerge.Register(yamlmerge.Format{
		Name:     "states",
		Priority: 20,
		Patterns: []string{"*.states.yaml", "*.states.yml"},
		Lists: []yamlmerge.ListKeySpec{
			{Path: "parameters", Fields: []string{"name"}, Label: "parameter"},
			{Path: "states", Fields: []string{"name"}, Label: "state"},
			{Path: "transitions", Fields: []string{"from", "to", "when"}, AltFields: [][]string{{"from", "to", "label"}, {"from", "to"}}, Label: "transition"},
		},
		Canonicalize: func(data []byte) ([]byte, error) {
			doc, err := animclip.ParseStateMachine(data)
			if err != nil {
				return nil, err
			}
			return animclip.EncodeStateMachine(doc)
		},
	})

	yamlmerge.Register(yamlmerge.Format{
		Name:     "cutscene",
		Priority: 20,
		Patterns: []string{"*.cutscene.yaml", "*.cutscene.yml"},
		Lists: []yamlmerge.ListKeySpec{
			{Path: "tracks", Fields: []string{"id"}, AltFields: [][]string{{"name"}}, Label: "track"},
			{Path: "tracks.*.clips", Fields: []string{"id"}, Label: "clip"},
		},
		Canonicalize: func(data []byte) ([]byte, error) {
			c, err := cutscene.Parse(data)
			if err != nil {
				return nil, err
			}
			return cutscene.Encode(c)
		},
	})

	yamlmerge.Register(yamlmerge.Format{
		Name:     "tileset",
		Priority: 20,
		Patterns: []string{"*.tileset.yaml", "*.tileset.yml"},
		Lists: []yamlmerge.ListKeySpec{
			{Path: "physicsLayers", Fields: []string{"name"}, Label: "physics layer"},
			{Path: "navigationLayers", Fields: []string{"name"}, Label: "navigation layer"},
			{Path: "terrains", Fields: []string{"name"}, Label: "terrain"},
			{Path: "tiles", Fields: []string{"id"}, Label: "tile", Sort: true},
		},
		Canonicalize: func(data []byte) ([]byte, error) {
			doc, err := tilemap.ParseTileset(data)
			if err != nil {
				return nil, err
			}
			return tilemap.EncodeTileset(doc)
		},
	})

	yamlmerge.Register(yamlmerge.Format{
		Name:     "resource",
		Priority: 25,
		Patterns: []string{
			"*.material.yaml", "*.material.yml",
			"*.curve.yaml", "*.curve.yml",
			"*.gradient.yaml", "*.gradient.yml",
			"*.animation.yaml", "*.animation.yml",
			"*.theme.yaml", "*.theme.yml",
			"*.buslayout.yaml", "*.buslayout.yml",
			"*.physics.yaml", "*.physics.yml",
			"*.animgraph.yaml", "*.animgraph.yml",
			"*.sound.yaml", "*.sound.yml",
			"*.music.yaml", "*.music.yml",
		},
		MatchContent: func(root map[string]any) bool {
			t, ok := root["type"].(string)
			return ok && t != ""
		},
		MapItemPaths: []string{"colors", "properties", "uniforms"},
		Lists: []yamlmerge.ListKeySpec{
			{Path: "keys", Fields: []string{"time"}, Label: "key"},
			{Path: "stops", Fields: []string{"pos"}, AltFields: [][]string{{"time"}}, Label: "stop"},
			{Path: "tracks", Fields: []string{"property"}, Label: "track"},
			{Path: "tracks.*.frames", Fields: []string{"time"}, Label: "frame"},
			{Path: "events", Fields: []string{"time", "name"}, Label: "event"},
			{Path: "buses", Fields: []string{"name"}, Label: "bus"},
			{Path: "parameters", Fields: []string{"name"}, Label: "parameter"},
			{Path: "states", Fields: []string{"name"}, Label: "state"},
		},
		Canonicalize: func(data []byte) ([]byte, error) {
			r, err := resource.Parse(data)
			if err != nil {
				return nil, err
			}
			return resource.Encode(r)
		},
	})

	yamlmerge.Register(yamlmerge.Format{
		Name:     "shader_material",
		Priority: 15,
		Patterns: []string{"*.material.yaml", "*.material.yml"},
		MatchContent: func(root map[string]any) bool {
			if _, hasType := root["type"]; hasType {
				return false
			}
			_, hasShader := root["shader"]
			return hasShader
		},
		MapItemPaths: []string{"uniforms", "textures"},
		Canonicalize: func(data []byte) ([]byte, error) {
			m, err := hotreload.ParseMaterial(data)
			if err != nil {
				return nil, err
			}
			return hotreload.EncodeMaterial(m)
		},
	})

	yamlmerge.Register(yamlmerge.Format{
		Name:     "datatable",
		Priority: 10,
		Patterns: []string{"*.table.yaml", "*.table.yml", "data/**/*.yaml", "data/**/*.yml"},
		MatchContent: func(root map[string]any) bool {
			_, hasVersion := root["version"]
			_, hasRows := root["rows"]
			return hasVersion && hasRows
		},
		Lists: []yamlmerge.ListKeySpec{
			{
				Path:      "rows",
				Fields:    []string{"id"},
				AltFields: [][]string{{"key"}, {"name"}, {"code"}, {"slug"}},
				Label:     "row",
			},
		},
		Canonicalize: func(data []byte) ([]byte, error) {
			doc, err := datatable.ParseDocument("", data)
			if err != nil {
				return nil, err
			}
			return doc.Marshal()
		},
	})

	yamlmerge.Register(yamlmerge.Format{
		Name:     "stringtable",
		Priority: 15,
		Patterns: []string{
			"*.strings.yaml", "*.strings.yml",
			"locales/**/*.yaml", "locales/**/*.yml",
			"strings/**/*.yaml", "strings/**/*.yml",
		},
		MatchContent: func(root map[string]any) bool {
			loc, ok := root["locale"].(string)
			if !ok || loc == "" {
				return false
			}
			_, hasStrings := root["strings"]
			_, hasPlurals := root["plurals"]
			return hasStrings || hasPlurals
		},
		MapItemPaths: []string{"strings", "plurals"},
		Canonicalize: func(data []byte) ([]byte, error) {
			st, err := l10n.ParseYAML(data)
			if err != nil {
				return nil, err
			}
			return l10n.EncodeYAML(st)
		},
	})

	yamlmerge.Register(yamlmerge.Format{
		Name:     "project",
		Priority: 25,
		Patterns: []string{"game.yaml"},
		MapItemPaths: []string{
			"runtime.memory.limitMB",
		},
		Lists: []yamlmerge.ListKeySpec{
			{Path: "autoload.scenes", Fields: []string{"name"}, Label: "autoload scene"},
			{Path: "autoload.resources", Fields: []string{"name"}, Label: "autoload resource"},
			{Path: "input.actions", Fields: []string{"name"}, Label: "action"},
			{Path: "input.axes", Fields: []string{"name"}, Label: "axis"},
			{Path: "input.motionAxes", Fields: []string{"name"}, Label: "motion axis"},
			{Path: "input.gamepadAxes", Fields: []string{"name"}, Label: "gamepad axis"},
			{Path: "audio.buses", Fields: []string{"name"}, Label: "audio bus"},
			{Path: "audio.concurrency", Fields: []string{"name"}, Label: "concurrency group"},
			{Path: "audio.duck", Fields: []string{"source", "target"}, Label: "audio duck"},
			{Path: "export.presets", Fields: []string{"name"}, Label: "export preset"},
			{Path: "navigation.agents", Fields: []string{"name"}, Label: "nav agent"},
			{Path: "packs", Fields: []string{"name"}, Label: "pack"},
		},
		Canonicalize: func(data []byte) ([]byte, error) {
			f, err := project.Parse(data)
			if err != nil {
				return nil, err
			}
			return project.Encode(f)
		},
	})
}
