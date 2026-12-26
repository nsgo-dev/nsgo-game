// Command gameschema writes the JSON Schema of every YAML format the game packages define, for editors and AI tools to validate and complete the files a game's author writes, and with -check verifies that the committed schemas match the Go types.
//
// Run it from the repository root: with no flags it rewrites docs/public/schemas, which is published at https://nsgo.games/schemas/; CI runs it with -check.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/battle"
	"github.com/nsgo-dev/nsgo-game/pkg/cards/deck"
	"github.com/nsgo-dev/nsgo-game/pkg/cues"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/farming"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	pluginmanifest "github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/nsgo-game/pkg/gametime"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema/sourcedocs"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/loot"
	"github.com/nsgo-dev/nsgo-game/pkg/match3"
	"github.com/nsgo-dev/nsgo-game/pkg/mergegame"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/modding/modtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/inbox"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/remoteconfig"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/roomstate"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/wire"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d/navbake3d"
	"github.com/nsgo-dev/nsgo-game/pkg/placement"
	"github.com/nsgo-dev/nsgo-game/pkg/progression"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/quest"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/rhythm"
	"github.com/nsgo-dev/nsgo-game/pkg/rts"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/spawn"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"github.com/nsgo-dev/nsgo-game/pkg/tags"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/playtest"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/templatemeta"
	"github.com/nsgo-dev/nsgo-game/pkg/vehicle3d"
	"github.com/nsgo-dev/nsgo-game/pkg/voxel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "gameschema: %v\n", err)
		os.Exit(1)
	}
}

// format is one YAML format with a published schema.
type format struct {
	// url is where the schema is published; its last element is the schema's file name.
	url   string
	title string
	// typ is the Go type a loader decodes the format into; nil when build makes the schema instead, as for a format a loader reads in several shapes or from unexported wire types.
	typ reflect.Type
	// build makes the schema of a format typ cannot reflect, given the options the tool fills from the format and its package's doc comments. It is nil for a format typ describes.
	build func(jsonschema.Options) (*jsonschema.Schema, error)
	// pkg is the directory of typ's package relative to the repository root, whose doc comments describe the schema's fields.
	pkg string
	// docPkgs lists additional package directories under pkg/ whose doc comments describe aliased types referenced by typ.
	docPkgs []string
	// version, when non-zero, is the only value the schema allows for the root's version property.
	version int
	// versionField names the root property that holds version; empty defaults to "version".
	versionField string
	// fieldName maps a struct field to its key, or skips it; nil uses jsonschema.YAMLField.
	fieldName func(reflect.StructField) jsonschema.Field
	// types overrides the schemas of Go types; nil uses durationTypes.
	types map[reflect.Type]*jsonschema.Schema
}

// sceneV2Fields names the Go fields of the scene document types that scene format version 2 added; the version 1 schema leaves them out, since Validate refuses them in a version 1 document.
var sceneV2Fields = map[string]bool{"Inherits": true, "LayerOverrides": true, "Overrides": true, "ParameterValues": true, "Scene": true, "Model": true, "ModelNode": true, "ModelMesh": true, "GridMap": true, "Occluder": true, "Particles": true, "Level": true, "TilesetFile": true, "TileLayers": true, "Chunks": true, "Fur": true}

// sceneV3Fields names the Go fields of the scene document types that scene format version 3 added; the version 1 and version 2 schemas leave them out, since Validate refuses them in older versions. TilemapDoc.OffsetX and TilemapDoc.OffsetY are also version 3, stripped per-definition below so CameraFollowDoc.OffsetX/OffsetY stay available in v1 and v2.
var sceneV3Fields = map[string]bool{"ParallaxX": true, "ParallaxY": true, "RepeatX": true, "RepeatY": true, "RepeatWidth": true, "RepeatHeight": true}

// sceneV4Fields names the Go fields of the scene document types that scene format version 4 added; older schemas leave them out, since Validate refuses them in versions 1-3.
var sceneV4Fields = map[string]bool{
	"Environment":           true,
	"Light":                 true,
	"ReflectionProbe":       true,
	"PlanarReflectionProbe": true,
	"LightProbeGrid":        true,
	"FogVolume":             true,
	"SmokeDomain":           true,
	"LiquidDomain":          true,
	"SoftBody3D":            true,
	"Terrain":               true,
	"CastShadow":            true,
	"RayVisibility":         true,
	"Holdout":               true,
	"ShadowCatcher":         true,
	"VisibilityRange":       true,
	"SkipOcclusion":         true,
	"ExtraCullMargin":       true,
	"MorphWeights":          true,
	"NodeMasks":             true,
	"Deform":                true,
	"Subdivide":             true,
	"ModelLights":           true,
	"ModelLightIntensity":   true,
	"Skin":                  true,
	"MaterialOverlay":       true,
	"ShaderParams":          true,
	"GridMapColliders":      true,
	"Orientation":           true,
	"StaggerAxis":           true,
	"StaggerIndex":          true,
	"HexSideLength":         true,
}

// isSceneV4Field reports whether f was added in scene format version 4, including ObjectDoc.Camera and ObjectOverride.Camera (distinct from SceneDoc.Camera, which is version 1), ObjectDoc.Layers / ObjectOverride.Layers (distinct from SceneDoc.Layers and DecalDoc.Layers), and ObjectDoc.Array / ObjectOverride.Array.
func isSceneV4Field(f reflect.StructField) bool {
	if sceneV4Fields[f.Name] {
		return true
	}
	if f.Type == reflect.TypeFor[*sceneformat.ArrayDoc]() {
		return true
	}
	if f.Name == "Camera" && f.Type == reflect.TypeFor[*sceneformat.Camera3DDoc]() {
		return true
	}
	return f.Name == "Layers" && (f.Type == reflect.TypeFor[uint32]() || f.Type == reflect.TypeFor[*uint32]())
}

// projectV1Field maps a project file field as jsonschema.YAMLField does, skipping the top-level plugins list version 2 added (FileVersion1 refuses it); a pack's plugins, a list of names, stays.
func projectV1Field(f reflect.StructField) jsonschema.Field {
	if f.Name == "Plugins" && f.Type == reflect.TypeFor[[]project.Plugin]() {
		return jsonschema.Field{Skip: true}
	}
	return jsonschema.YAMLField(f)
}

// sceneV1Field maps a scene document field as jsonschema.YAMLField does, skipping the fields versions 2, 3 and 4 added.
func sceneV1Field(f reflect.StructField) jsonschema.Field {
	if sceneV2Fields[f.Name] || sceneV3Fields[f.Name] || isSceneV4Field(f) {
		return jsonschema.Field{Skip: true}
	}
	return jsonschema.YAMLField(f)
}

// sceneV2Field maps a scene document field as jsonschema.YAMLField does, skipping the fields versions 3 and 4 added.
func sceneV2Field(f reflect.StructField) jsonschema.Field {
	if sceneV3Fields[f.Name] || isSceneV4Field(f) {
		return jsonschema.Field{Skip: true}
	}
	return jsonschema.YAMLField(f)
}

// sceneV3Field maps a scene document field as jsonschema.YAMLField does, skipping the fields version 4 added.
func sceneV3Field(f reflect.StructField) jsonschema.Field {
	if isSceneV4Field(f) {
		return jsonschema.Field{Skip: true}
	}
	return jsonschema.YAMLField(f)
}

// libraryIndexV2Fields names the Go fields of library.Index and library.Entry that index version 2 added; the version 1 schema leaves them out, since ValidateIndex refuses them in a version 1 index.
var libraryIndexV2Fields = map[string]bool{"Plugins": true, "Publishers": true, "Authors": true, "Homepage": true, "Icon": true, "Screenshots": true, "Publisher": true, "Certificate": true, "Signature": true, "Review": true}

// libraryIndexV1Field maps a library index field as jsonschema.YAMLField does, skipping the fields version 2 added.
func libraryIndexV1Field(f reflect.StructField) jsonschema.Field {
	if libraryIndexV2Fields[f.Name] {
		return jsonschema.Field{Skip: true}
	}
	return jsonschema.YAMLField(f)
}

// tilesetV2Fields names the Go fields of TilesetDoc and TileDoc that tileset format version 2 added; the version 1 schema leaves them out, since ValidateTileset refuses them in a version 1 document.
var tilesetV2Fields = map[string]bool{
	"PhysicsLayers":    true,
	"NavigationLayers": true,
	"CustomData":       true,
	"Scenes":           true,
	"Physics":          true,
	"Navigation":       true,
	"Data":             true,
	"YSortOriginY":     true,
	"Alternatives":     true,
	"AnimationSpeed":   true,
	"AnimationMode":    true,
	"Edge":             true,
}

// tilesetV1Field maps a tileset document field as jsonschema.YAMLField does, skipping the physics/navigation layer fields version 2 added.
func tilesetV1Field(f reflect.StructField) jsonschema.Field {
	if tilesetV2Fields[f.Name] {
		return jsonschema.Field{Skip: true}
	}
	return jsonschema.YAMLField(f)
}

// modV2Fields names the Go fields of ModManifest that manifestVersion 2 added; the version 1 schema leaves them out, since ParseManifest refuses them in a version 1 manifest.
var modV2Fields = map[string]bool{"Target": true, "OptionalDependencies": true, "Conflicts": true, "Platforms": true, "Contributes": true}

// modV1Field maps a ModManifest field as jsonschema.YAMLField does, skipping the fields manifestVersion 2 added.
func modV1Field(f reflect.StructField) jsonschema.Field {
	if modV2Fields[f.Name] {
		return jsonschema.Field{Skip: true}
	}
	return jsonschema.YAMLField(f)
}

// modkitField maps a Surface field as jsonschema.YAMLField does, skipping SampleModSpec.HostCapabilities because surfaceSampleWire encodes both built-in and dotted host capabilities in capabilities.
func modkitField(f reflect.StructField) jsonschema.Field {
	if f.Name == "HostCapabilities" && f.Type == reflect.TypeFor[[]string]() {
		return jsonschema.Field{Skip: true}
	}
	return jsonschema.YAMLField(f)
}

// screenV2Fields names the Go fields of ScreenNodeDoc that screen format version 2 added; the version 1 schema leaves them out, since ValidateScreen refuses them in a version 1 file.
var screenV2Fields = map[string]bool{"Screen": true, "Overrides": true}

// screenV1Field maps a screen document field as jsonschema.YAMLField does, skipping the fragment fields version 2 added.
func screenV1Field(f reflect.StructField) jsonschema.Field {
	if screenV2Fields[f.Name] {
		return jsonschema.Field{Skip: true}
	}
	return jsonschema.YAMLField(f)
}

// importV2Fields names the Go fields of importsettings.File that version 2 added; the version 1 schema leaves them out, since Validate refuses them in a version 1 sidecar.
var importV2Fields = map[string]bool{"Plugin": true}

// importV1Field maps an importsettings.File field as jsonschema.YAMLField does, skipping the plugin section added in version 2.
func importV1Field(f reflect.StructField) jsonschema.Field {
	if importV2Fields[f.Name] {
		return jsonschema.Field{Skip: true}
	}
	return jsonschema.YAMLField(f)
}

// editorSettingsV1Field maps an EditorSettings field as jsonschema.YAMLField does, skipping agent.generators added in version 2.
func editorSettingsV1Field(f reflect.StructField) jsonschema.Field {
	if f.Name == "Generators" {
		return jsonschema.Field{Skip: true}
	}
	return jsonschema.YAMLField(f)
}

// formats lists every format gameschema writes a schema for. A format that gets a typed YAML loader adds its entry here, and a newer version of a format adds a new entry beside earlier ones, since files that name an old schema keep naming it.
var formats = []format{
	{url: templatemeta.SchemaURL, title: "NSGo project template manifest (version 1)", typ: reflect.TypeFor[templatemeta.Manifest](), pkg: "tooling/templatemeta", version: templatemeta.Version},
	{
		url:     assets.GroupsSchemaURL,
		title:   "NSGo asset groups manifest (version 1)",
		typ:     reflect.TypeFor[assets.GroupsFile](),
		pkg:     "assets",
		version: assets.GroupsVersion,
	},
	{
		url:       sceneformat.SchemaURL,
		title:     "NSGo game scene (version 1)",
		typ:       reflect.TypeFor[sceneformat.SceneDoc](),
		pkg:       "sceneformat",
		version:   1,
		fieldName: sceneV1Field,
	},
	{
		url:       sceneformat.SchemaURLV2,
		title:     "NSGo game scene (version 2)",
		typ:       reflect.TypeFor[sceneformat.SceneDoc](),
		pkg:       "sceneformat",
		version:   2,
		fieldName: sceneV2Field,
	},
	{
		url:       sceneformat.SchemaURLV3,
		title:     "NSGo game scene (version 3)",
		typ:       reflect.TypeFor[sceneformat.SceneDoc](),
		pkg:       "sceneformat",
		version:   3,
		fieldName: sceneV3Field,
	},
	{
		url:     sceneformat.SchemaURLV4,
		title:   "NSGo game scene (version 4)",
		typ:     reflect.TypeFor[sceneformat.SceneDoc](),
		pkg:     "sceneformat",
		version: 4,
	},
	{
		url:   tilemap.TilesetSchemaURL,
		title: "NSGo game tileset (version 1)",
		// The corner terrain mode is a version 2 rule, so the published version 1 schema leaves it out of the mode enum.
		build: func(opts jsonschema.Options) (*jsonschema.Schema, error) {
			s, err := jsonschema.Reflect(reflect.TypeFor[tilemap.TilesetDoc](), opts)
			if err != nil {
				return nil, err
			}
			terrain := s.Definitions["TerrainDoc"]
			if terrain == nil || terrain.Property("mode") == nil {
				return nil, errors.New("tileset schema has no terrain mode property")
			}
			terrain.Property("mode").Enum = []any{"cardinal", "blob"}
			return s, nil
		},
		pkg:       "tilemap",
		version:   tilemap.TilesetFormatVersion,
		fieldName: tilesetV1Field,
		// ParseTileset decodes durations straight into time.Duration, which go.yaml.in/yaml/v3 reads only from a string.
		types: durationStringTypes,
	},
	{
		url:     tilemap.TilesetSchemaURLV2,
		title:   "NSGo game tileset (version 2)",
		typ:     reflect.TypeFor[tilemap.TilesetDoc](),
		pkg:     "tilemap",
		version: tilemap.TilesetCurrentVersion,
		types:   durationStringTypes,
	},
	{
		url:     tilemap.PatternSchemaURL,
		title:   "NSGo game tile pattern (version 1)",
		typ:     reflect.TypeFor[tilemap.TilePatternDoc](),
		pkg:     "tilemap",
		version: tilemap.PatternFormatVersion,
	},
	{
		url:       importsettings.SchemaURL,
		title:     "NSGo game import settings (version 1)",
		typ:       reflect.TypeFor[importsettings.File](),
		pkg:       "importsettings",
		version:   importsettings.MinVersion,
		fieldName: importV1Field,
	},
	{
		url:     importsettings.SchemaURLV2,
		title:   "NSGo game import settings (version 2)",
		typ:     reflect.TypeFor[importsettings.File](),
		pkg:     "importsettings",
		version: importsettings.CurrentVersion,
	},
	{
		url:   importsettings.AssetSourceSchemaURL,
		title: "NSGo game generated asset source (version 1)",
		// Version 1 accepts any single-line kind; the kind enum is a version 2 rule, so the published version 1 schema leaves it out.
		build: func(opts jsonschema.Options) (*jsonschema.Schema, error) {
			s, err := jsonschema.Reflect(reflect.TypeFor[importsettings.AssetSource](), opts)
			if err != nil {
				return nil, err
			}
			kind := s.Property("kind")
			if kind == nil {
				return nil, errors.New("asset source schema has no kind property")
			}
			kind.Enum = nil
			return s, nil
		},
		pkg:     "importsettings",
		version: importsettings.AssetSourceVersion,
	},
	{
		url:     importsettings.AssetSourceSchemaURLV2,
		title:   "NSGo game generated asset source (version 2)",
		typ:     reflect.TypeFor[importsettings.AssetSource](),
		pkg:     "importsettings",
		version: importsettings.AssetSourceCurrentVersion,
	},
	{
		url:     voxel.SchemaURL,
		title:   "NSGo game voxel world (version 1)",
		typ:     reflect.TypeFor[voxel.WorldDoc](),
		pkg:     "voxel",
		version: voxel.FormatVersion,
	},
	{
		url:     l10n.SchemaURL,
		title:   "NSGo game localization string table (version 1)",
		typ:     reflect.TypeFor[l10n.StringTable](),
		pkg:     "l10n",
		version: l10n.StringTableVersion,
	},
	{
		url:     world3d.TerrainSchemaURL,
		title:   "NSGo game terrain definition (version 1)",
		typ:     reflect.TypeFor[world3d.TerrainDoc](),
		pkg:     "world3d",
		version: world3d.TerrainFormatVersion,
	},
	{
		url:     world3d.GridMapSchemaURL,
		title:   "NSGo game 3D grid map (version 1)",
		typ:     reflect.TypeFor[world3d.GridMapDoc](),
		pkg:     "world3d",
		version: world3d.GridMapFormatVersion,
	},
	{
		url:     world3d.FoliageSchemaURL,
		title:   "NSGo game 3D foliage layers (version 1)",
		typ:     reflect.TypeFor[world3d.FoliageDoc](),
		pkg:     "world3d",
		version: world3d.FoliageFormatVersion,
	},
	{
		url:     navbake3d.SchemaURL,
		title:   "NSGo game navigation mesh (version 1)",
		typ:     reflect.TypeFor[navbake3d.File](),
		pkg:     "pathfind3d/navbake3d",
		version: navbake3d.FormatVersion,
	},
	{
		url:     render3d.LightProbeGridSchemaURL,
		title:   "NSGo game baked light probe grid (version 1)",
		typ:     reflect.TypeFor[render3d.LightProbeGridDoc](),
		pkg:     "render3d",
		version: render3d.LightProbeGridVersion,
	},
	{
		url:     render3d.LightmapSidecarSchemaURL,
		title:   "NSGo game baked scene lightmap sidecar (version 1)",
		typ:     reflect.TypeFor[render3d.LightmapSidecarDoc](),
		pkg:     "render3d",
		version: render3d.LightmapSidecarVersion,
	},
	{
		url:     render3d.ShaderGraphSchemaURL,
		title:   "NSGo game declarative shader graph (version 1)",
		typ:     reflect.TypeFor[render3d.ShaderGraph](),
		pkg:     "render3d",
		version: render3d.ShaderGraphVersion,
	},
	{
		url:     render3d.PipelineManifestSchemaURL,
		title:   "NSGo game GPU pipeline variant manifest (version 1)",
		typ:     reflect.TypeFor[render3d.PipelineManifest](),
		pkg:     "render3d",
		version: render3d.PipelineManifestVersion,
	},
	{
		url:       project.SchemaURLV1,
		title:     "NSGo game project (version 1)",
		typ:       reflect.TypeFor[project.FileVersion1](),
		pkg:       "project",
		version:   1,
		fieldName: projectV1Field,
	},
	{
		url:     project.SchemaURL,
		title:   "NSGo game project (version 2)",
		typ:     reflect.TypeFor[project.File](),
		pkg:     "project",
		version: project.CurrentVersion,
	},
	{
		url:     project.BriefSchemaURL,
		title:   "NSGo game brief (version 1)",
		typ:     reflect.TypeFor[project.Brief](),
		pkg:     "project",
		version: project.BriefVersion,
	},
	{
		url:   project.AssetsPlanSchemaURL,
		title: "NSGo game assets plan (version 1)",
		// A generator line starts with the tool that owns it, which a struct tag cannot say.
		build: func(opts jsonschema.Options) (*jsonschema.Schema, error) {
			s, err := jsonschema.Reflect(reflect.TypeFor[project.AssetsPlan](), opts)
			if err != nil {
				return nil, err
			}
			gen := s.Definitions["AssetsPlanItem"].Property("generator")
			if gen == nil {
				return nil, errors.New("assets plan schema has no generator property")
			}
			gen.Pattern = project.AssetsPlanGeneratorPattern
			return s, nil
		},
		pkg:     "project",
		version: project.AssetsPlanVersion,
	},
	{
		url:     ai.BTSchemaURL,
		title:   "NSGo game behavior tree (version 1)",
		typ:     reflect.TypeFor[ai.BehaviorTreeDoc](),
		pkg:     "ai",
		version: ai.BTFormatVersion,
	},
	{
		url:     ai.StateTreeSchemaURL,
		title:   "NSGo game AI state tree (version 1)",
		typ:     reflect.TypeFor[ai.StateTreeDoc](),
		pkg:     "ai",
		version: ai.StateTreeFormatVersion,
	},
	{
		url:   cutscene.SchemaURL,
		title: "NSGo game cutscene (version 1)",
		build: func(opts jsonschema.Options) (*jsonschema.Schema, error) {
			return cutscene.Schema(cutscene.MinVersion, opts)
		},
		pkg: "cutscene",
	},
	{
		url:   cutscene.SchemaURLV2,
		title: "NSGo game cutscene (version 2)",
		build: func(opts jsonschema.Options) (*jsonschema.Schema, error) {
			return cutscene.Schema(cutscene.CurrentVersion, opts)
		},
		pkg: "cutscene",
	},
	{
		url:     playtest.SchemaURL,
		title:   "NSGo game playtest (version 1)",
		typ:     reflect.TypeFor[playtest.Config](),
		pkg:     "tooling/playtest",
		version: playtest.CurrentVersion,
	},
	{
		url:     input.TouchLayoutSchemaURL,
		title:   "NSGo game touch layout (version 1)",
		typ:     reflect.TypeFor[input.TouchLayout](),
		pkg:     "input",
		version: input.TouchLayoutVersion,
		// ParseTouchLayout decodes idleAfter straight into time.Duration, which go.yaml.in/yaml/v3 reads only from a string.
		types: durationStringTypes,
	},
	{
		url:     input.RumblePatternSchemaURL,
		title:   "NSGo game rumble pattern (version 1)",
		typ:     reflect.TypeFor[input.RumblePatternDoc](),
		pkg:     "input",
		version: input.RumblePatternVersion,
	},
	{
		url:       gameui.ScreenSchemaURL,
		title:     "NSGo game UI screen (version 1)",
		typ:       reflect.TypeFor[gameui.ScreenDoc](),
		pkg:       "gameui/gamewidget",
		version:   gameui.ScreenMinVersion,
		fieldName: screenV1Field,
	},
	{
		url:     gameui.ScreenSchemaURLV2,
		title:   "NSGo game UI screen (version 2)",
		typ:     reflect.TypeFor[gameui.ScreenDoc](),
		pkg:     "gameui/gamewidget",
		version: gameui.ScreenFormatVersion,
	},
	{
		url:     gameui.CreditsSchemaURL,
		title:   "NSGo game credits (version 1)",
		typ:     reflect.TypeFor[gameui.CreditsFile](),
		pkg:     "gameui/gamewidget",
		version: gameui.CreditsFileVersion,
	},
	{
		url:     animclip.StateMachineSchemaURL,
		title:   "NSGo game sprite animation state machine (version 1)",
		typ:     reflect.TypeFor[animclip.StateMachineDoc](),
		pkg:     "animclip",
		version: animclip.StateMachineVersion,
	},
	{
		url:     particles.SchemaURL,
		title:   "NSGo game 2D particle emitter (version 1)",
		typ:     reflect.TypeFor[particles.EmitterDoc](),
		pkg:     "particles",
		version: particles.FormatVersion,
		types:   durationStringTypes,
	},
	{
		url:     particles.Schema3DURL,
		title:   "NSGo game 3D particle emitter (version 1)",
		typ:     reflect.TypeFor[particles.Emitter3DDoc](),
		pkg:     "particles",
		version: particles.FormatVersion,
		types:   durationStringTypes,
	},
	{
		url:     modding.WorkshopSchemaURL,
		title:   "NSGo game Steam Workshop metadata (version 1)",
		typ:     reflect.TypeFor[modding.WorkshopMetadata](),
		pkg:     "modding",
		version: modding.WorkshopMetadataVersion,
	},
	{
		url:     hotreload.MaterialSchemaURL,
		title:   "NSGo game shader material (version 1)",
		typ:     reflect.TypeFor[hotreload.MaterialDef](),
		pkg:     "tooling/hotreload",
		version: hotreload.MaterialVersion,
	},
	{
		url:   resource.SchemaURL,
		title: "NSGo game resource (version 1)",
		build: resource.Schema,
		pkg:   "resource",
	},
	{
		url:     skeletal.SchemaURL,
		title:   "NSGo game skeletal rig (version 1)",
		build:   skeletal.Schema,
		pkg:     "skeletal",
		version: skeletal.FormatVersion,
	},
	{
		url:     library.SchemaURL,
		title:   "NSGo game library pack manifest (version 1)",
		typ:     reflect.TypeFor[library.Manifest](),
		pkg:     "tooling/library",
		version: library.ManifestVersion,
	},
	{
		url:       library.IndexSchemaURL,
		title:     "NSGo game library index (version 1)",
		typ:       reflect.TypeFor[library.Index](),
		pkg:       "tooling/library",
		version:   library.IndexMinVersion,
		fieldName: libraryIndexV1Field,
	},
	{
		url:     library.IndexSchemaURLV2,
		title:   "NSGo game library index (version 2)",
		typ:     reflect.TypeFor[library.Index](),
		pkg:     "tooling/library",
		version: library.IndexVersion,
	},
	{
		url:   datatable.SchemaURL,
		title: "NSGo game data table (version 1)",
		build: datatable.EnvelopeSchema,
		pkg:   "datatable",
	},
	{
		url:   stats.SchemaURLV1,
		title: "NSGo game stats file (version 1)",
		build: func(opts jsonschema.Options) (*jsonschema.Schema, error) {
			return stats.SchemaForVersion(stats.MinVersion, opts)
		},
		pkg:     "stats",
		version: stats.MinVersion,
	},
	{
		url:   stats.SchemaURLV2,
		title: "NSGo game stats file (version 2)",
		build: func(opts jsonschema.Options) (*jsonschema.Schema, error) {
			return stats.SchemaForVersion(stats.CurrentVersion, opts)
		},
		pkg:     "stats",
		version: stats.CurrentVersion,
		types:   statsV2Types,
	},
	{
		url:   inventory.SchemaURLV1,
		title: "NSGo game item catalog (version 1)",
		build: func(opts jsonschema.Options) (*jsonschema.Schema, error) {
			return inventory.SchemaForVersion(inventory.MinVersion, opts)
		},
		pkg: "inventory",
	},
	{
		url:   inventory.SchemaURLV2,
		title: "NSGo game item catalog (version 2)",
		build: func(opts jsonschema.Options) (*jsonschema.Schema, error) {
			return inventory.SchemaForVersion(inventory.CurrentVersion, opts)
		},
		pkg: "inventory",
	},
	{
		url:   quest.SchemaURL,
		title: "NSGo game quest book (version 1)",
		build: func(opts jsonschema.Options) (*jsonschema.Schema, error) {
			return quest.Schema(quest.MinVersion, opts)
		},
		pkg:     "quest",
		version: quest.MinVersion,
	},
	{
		url:   quest.SchemaURLV2,
		title: "NSGo game quest book (version 2)",
		build: func(opts jsonschema.Options) (*jsonschema.Schema, error) {
			return quest.Schema(quest.FormatVersion, opts)
		},
		pkg:     "quest",
		version: quest.FormatVersion,
	},
	{
		url:     loot.SchemaURL,
		title:   "NSGo game loot tables (version 1)",
		typ:     reflect.TypeFor[loot.Document](),
		pkg:     "loot",
		version: loot.CurrentVersion,
		types:   lootSchemaTypes,
	},
	{
		url:     placement.SchemaURL,
		title:   "NSGo game placement footprints (version 1)",
		typ:     reflect.TypeFor[placement.Document](),
		pkg:     "placement",
		version: placement.Version,
	},
	{
		url:     rhythm.SchemaURL,
		title:   "NSGo game beat map (version 1)",
		typ:     reflect.TypeFor[rhythm.BeatMap](),
		pkg:     "rhythm",
		version: rhythm.BeatMapVersion,
	},
	{
		url:     rhythm.ChartSchemaURL,
		title:   "NSGo game note chart (version 1)",
		typ:     reflect.TypeFor[rhythm.Chart](),
		pkg:     "rhythm",
		version: rhythm.ChartVersion,
	},
	{
		url:     rts.MapSchemaURL,
		title:   "NSGo game RTS map (version 1)",
		typ:     reflect.TypeFor[rts.MapDoc](),
		pkg:     "rts",
		version: rts.MapVersion,
	},
	{
		url:     vehicle3d.TrackSchemaURL,
		title:   "NSGo game vehicle3d track (version 1)",
		typ:     reflect.TypeFor[vehicle3d.Track](),
		pkg:     "vehicle3d",
		version: vehicle3d.TrackVersion,
	},
	{
		url:       editor.SettingsSchemaURL,
		title:     "NSGo game editor settings (version 1)",
		typ:       reflect.TypeFor[editor.EditorSettings](),
		pkg:       "editor",
		version:   editor.SettingsVersion,
		fieldName: editorSettingsV1Field,
	},
	{
		url:     editor.SettingsSchemaURLV2,
		title:   "NSGo game editor settings (version 2)",
		typ:     reflect.TypeFor[editor.EditorSettings](),
		pkg:     "editor",
		version: editor.SettingsCurrentVersion,
	},
	{
		url:     editor.PermissionsSchemaURL,
		title:   "NSGo game editor MCP permissions (version 1)",
		typ:     reflect.TypeFor[editor.PermissionsFile](),
		pkg:     "editor",
		version: editor.PermissionsVersion,
	},
	{
		url:     editor.AutomationsSchemaURL,
		title:   "NSGo game editor agent automations (version 1)",
		typ:     reflect.TypeFor[editor.AutomationsFile](),
		pkg:     "editor",
		version: editor.AutomationsVersion,
	},
	{
		url:     editor.UsageSchemaURL,
		title:   "NSGo game editor agent usage (version 1)",
		typ:     reflect.TypeFor[editor.UsageFile](),
		pkg:     "editor",
		version: editor.UsageFileVersion,
	},
	{
		url:     editor.AgentThreadSchemaURL,
		title:   "NSGo game editor agent thread (version 1)",
		typ:     reflect.TypeFor[editor.AgentThread](),
		pkg:     "editor",
		version: editor.AgentThreadFileVersion,
	},
	{
		url:     editor.CheckpointSchemaURL,
		title:   "NSGo game editor checkpoint manifest (version 1)",
		typ:     reflect.TypeFor[editor.CheckpointManifest](),
		pkg:     "editor",
		version: editor.CheckpointVersion,
	},
	{
		url:     wire.SchemaURL,
		title:   "NSGo game netplay wire message schema (version 1)",
		typ:     reflect.TypeFor[wire.Schema](),
		pkg:     "online/netplay/wire",
		version: wire.CurrentVersion,
	},
	{
		url:     roomstate.SchemaURL,
		title:   "NSGo game netplay room state schema (version 1)",
		typ:     reflect.TypeFor[roomstate.Schema](),
		pkg:     "online/netplay/roomstate",
		version: roomstate.CurrentVersion,
	},
	{
		url:     netplay.ReplicationSchemaURL,
		title:   "NSGo game netplay world replication configuration (version 1)",
		typ:     reflect.TypeFor[netplay.ReplicationDocument](),
		pkg:     "online/netplay",
		version: netplay.ReplicationConfigVersion,
	},
	{
		url:          modding.SchemaURL,
		title:        "NSGo game mod manifest (version 1)",
		typ:          reflect.TypeFor[modding.ModManifest](),
		pkg:          "modding",
		version:      modding.MinManifestVersion,
		versionField: "manifestVersion",
		fieldName:    modV1Field,
		types:        modManifestTypes,
	},
	{
		url:          modding.SchemaURLV2,
		title:        "NSGo game mod manifest (version 2)",
		typ:          reflect.TypeFor[modding.ModManifest](),
		pkg:          "modding",
		version:      modding.ManifestVersion,
		versionField: "manifestVersion",
		types:        modManifestTypes,
	},
	{
		url:       modding.SurfaceSchemaURL,
		title:     "NSGo game mod kit surface (version 1)",
		typ:       reflect.TypeFor[modding.Surface](),
		pkg:       "modding",
		docPkgs:   []string{"modding/modsurface"},
		version:   modding.SurfaceVersion,
		fieldName: modkitField,
		types:     modManifestTypes,
	},
	{
		url:     modtest.SchemaURL,
		title:   "NSGo game mod test suite (version 1)",
		typ:     reflect.TypeFor[modtest.Suite](),
		pkg:     "modding/modtest",
		version: modtest.SuiteVersion,
	},
	{
		url:          pluginmanifest.SchemaURL,
		title:        "NSGo game plugin manifest (version 1)",
		typ:          reflect.TypeFor[pluginmanifest.Manifest](),
		pkg:          "gameplugin/manifest",
		version:      pluginmanifest.ManifestVersion,
		versionField: "manifestVersion",
	},
	{
		url:     liveops.AdsSchemaURL,
		title:   "NSGo game mini-game ads (version 1)",
		typ:     reflect.TypeFor[liveops.AdsConfig](),
		pkg:     "online/liveops",
		version: liveops.AdsVersion,
		// ParseAds reads interstitialInterval only as a Go duration string.
		types: durationStringTypes,
	},
	{
		url:     liveops.RemindersSchemaURL,
		title:   "NSGo game local reminders (version 1)",
		typ:     reflect.TypeFor[liveops.RemindersConfig](),
		pkg:     "online/liveops",
		version: liveops.RemindersVersion,
		// ParseReminders decodes delay straight into time.Duration, which go.yaml.in/yaml/v3 reads only from a string.
		types: durationStringTypes,
	},
	{
		url:     inbox.NewsSchemaURL,
		title:   "NSGo game liveops news feed (version 1)",
		typ:     reflect.TypeFor[inbox.NewsConfig](),
		pkg:     "online/liveops/inbox",
		version: inbox.NewsVersion,
	},
	{
		url:     inbox.CodesSchemaURL,
		title:   "NSGo game redeemable gift and promo code campaigns (version 1)",
		typ:     reflect.TypeFor[inbox.CodesConfig](),
		pkg:     "online/liveops/inbox",
		version: inbox.CodesVersion,
		// ParseCodes decodes rateLimit.window straight into time.Duration, which go.yaml.in/yaml/v3 reads only from a string.
		types: durationStringTypes,
	},
	{
		url:     remoteconfig.SchemaURL,
		title:   "NSGo game signed remote config and A/B experiments (version 1)",
		typ:     reflect.TypeFor[remoteconfig.Document](),
		pkg:     "online/liveops/remoteconfig",
		version: remoteconfig.FormatVersion,
		// Parse decodes account age durations strictly as Go duration strings.
		types: durationStringTypes,
	},
	{
		url:     flow.VarsSchemaURL,
		title:   "NSGo game variables and switches (version 1)",
		typ:     reflect.TypeFor[flow.VarsDoc](),
		pkg:     "flow",
		version: flow.VarsFormatVersion,
	},
	{
		url:     flow.MapEventSchemaURL,
		title:   "NSGo game map event (version 1)",
		typ:     reflect.TypeFor[flow.MapEventDoc](),
		pkg:     "flow",
		version: flow.MapEventVersion,
	},
	{
		url:     spawn.SchemaURL,
		title:   "NSGo game spawn schedule (version 1)",
		typ:     reflect.TypeFor[spawn.Document](),
		pkg:     "spawn",
		version: spawn.CurrentVersion,
	},
	{
		url:     match3.SchemaURL,
		title:   "NSGo game match-3 level (version 1)",
		typ:     reflect.TypeFor[match3.Level](),
		pkg:     "match3",
		version: match3.FormatVersion,
		// ParseLevel decodes timeLimit directly into time.Duration, which go.yaml.in/yaml/v3 reads only from a string.
		types: durationStringTypes,
	},
	{
		url:     deck.CardSetSchemaURL,
		title:   "NSGo game card set (version 1)",
		typ:     reflect.TypeFor[deck.CardSet](),
		pkg:     "cards/deck",
		version: deck.CardSetFormatVersion,
	},
	{
		url:     mergegame.SchemaURL,
		title:   "NSGo game merge chains (version 1)",
		typ:     reflect.TypeFor[mergegame.Document](),
		pkg:     "mergegame",
		version: mergegame.FormatVersion,
	},
	{
		url:     mergegame.GeneratorsSchemaURL,
		title:   "NSGo game merge generators (version 1)",
		typ:     reflect.TypeFor[mergegame.Generators](),
		pkg:     "mergegame",
		version: mergegame.GeneratorsVersion,
		// ParseGenerators decodes recharge directly into time.Duration, which go.yaml.in/yaml/v3 reads only from a string.
		types: durationStringTypes,
	},
	{
		url:     mergegame.OrdersSchemaURL,
		title:   "NSGo game merge orders (version 1)",
		typ:     reflect.TypeFor[mergegame.Orders](),
		pkg:     "mergegame",
		version: mergegame.OrdersVersion,
	},
	{
		url:     cues.SchemaURL,
		title:   "NSGo game gameplay cue mappings (version 1)",
		typ:     reflect.TypeFor[cues.Set](),
		pkg:     "cues",
		version: cues.CurrentVersion,
	},
	{
		url:     progression.SchemaURL,
		title:   "NSGo game level progression manifest (version 1)",
		typ:     reflect.TypeFor[progression.Manifest](),
		pkg:     "progression",
		version: progression.ManifestVersion,
	},
	{
		url:     progression.PackSchemaURL,
		title:   "NSGo game level progression pack (version 1)",
		typ:     reflect.TypeFor[progression.Pack](),
		pkg:     "progression",
		version: progression.FormatVersion,
	},
	{
		url:     social.SchemaURL,
		title:   "NSGo game social service configuration (version 1)",
		typ:     reflect.TypeFor[social.Config](),
		pkg:     "online/social",
		version: social.ConfigVersion,
	},
	{
		url:     battle.RulesSchemaURL,
		title:   "NSGo game battle rules (version 1)",
		typ:     reflect.TypeFor[battle.Rules](),
		pkg:     "battle",
		version: battle.RulesVersion,
	},
	{
		url:     battle.StatesSchemaURL,
		title:   "NSGo game battle states (version 1)",
		typ:     reflect.TypeFor[battle.StatesFile](),
		pkg:     "battle",
		version: battle.StatesVersion,
	},
	{
		url:     gametime.CalendarSchemaURL,
		title:   "NSGo game calendar (version 1)",
		typ:     reflect.TypeFor[gametime.Calendar](),
		pkg:     "gametime",
		version: gametime.CalendarFormatVersion,
		// ParseCalendar decodes realPerGameMinute straight into time.Duration, which go.yaml.in/yaml/v3 reads only from a string.
		types: durationStringTypes,
	},
	{
		url:     gametime.ScheduleSchemaURL,
		title:   "NSGo game daily schedules (version 1)",
		typ:     reflect.TypeFor[gametime.ScheduleBook](),
		pkg:     "gametime",
		version: gametime.ScheduleFormatVersion,
	},
	{
		url:     gametime.DayNightSchemaURL,
		title:   "NSGo game day-night lighting (version 1)",
		typ:     reflect.TypeFor[gametime.DayNight](),
		pkg:     "gametime",
		version: gametime.DayNightFormatVersion,
	},
	{
		url:     farming.CropsSchemaURL,
		title:   "NSGo game crops (version 1)",
		typ:     reflect.TypeFor[farming.CropBook](),
		pkg:     "farming",
		version: farming.CropsFormatVersion,
	},
	{
		url:     inventory.RecipeSchemaURL,
		title:   "NSGo game crafting recipe book (version 1)",
		typ:     reflect.TypeFor[inventory.RecipeBookDoc](),
		pkg:     "inventory",
		version: inventory.RecipeFormatVersion,
		types:   recipeBookTypes,
	},
}

// lootSchemaTypes maps loot.Range to the two forms its loader reads: a single integer, or a mapping with both min and max.
var lootSchemaTypes = map[reflect.Type]*jsonschema.Schema{
	reflect.TypeFor[loot.Range](): {
		Description: "An inclusive integer range [min, max], written as the integer min when min equals max and as a min/max mapping otherwise.",
		OneOf: []*jsonschema.Schema{
			{Types: []jsonschema.Type{jsonschema.TypeInteger}},
			{
				Types: []jsonschema.Type{jsonschema.TypeObject},
				Properties: []jsonschema.Property{
					{Name: "min", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeInteger}}},
					{Name: "max", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeInteger}}},
				},
				Required:             []string{"min", "max"},
				AdditionalProperties: jsonschema.False(),
			},
		},
	},
}

// statsV2Types describes tags.QueryDoc's authored form, which its YAML marshaler writes as a mapping of dotted tag names or nested queries; the reflector cannot see that method, so the schema refers to the QueryDoc definition generate adds.
var statsV2Types = map[reflect.Type]*jsonschema.Schema{
	reflect.TypeFor[tags.QueryDoc](): {Ref: "#/definitions/QueryDoc"},
}

// queryDocSchema returns the authored tag query shape: optional all, any and none lists whose entries are dotted tag names or nested queries.
func queryDocSchema() *jsonschema.Schema {
	terms := func() *jsonschema.Schema {
		return &jsonschema.Schema{
			Types: []jsonschema.Type{jsonschema.TypeArray},
			Items: &jsonschema.Schema{
				Description: "A dotted tag name, or a nested tag query.",
				OneOf: []*jsonschema.Schema{
					{Types: []jsonschema.Type{jsonschema.TypeString}},
					{Ref: "#/definitions/QueryDoc"},
				},
			},
		}
	}
	return &jsonschema.Schema{
		Description: "QueryDoc is a tag query: every all term must match, at least one any term must match, and no none term may match.",
		Types:       []jsonschema.Type{jsonschema.TypeObject},
		Properties: []jsonschema.Property{
			{Name: "all", Schema: terms()},
			{Name: "any", Schema: terms()},
			{Name: "none", Schema: terms()},
		},
		AdditionalProperties: jsonschema.False(),
	}
}

// modManifestTypes maps modding.Capability (a Go bitmask) to its YAML sequence form of built-in and dotted host capability names.
var modManifestTypes = map[reflect.Type]*jsonschema.Schema{
	reflect.TypeFor[modding.Capability](): {
		Types: []jsonschema.Type{jsonschema.TypeArray},
		Items: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeString}},
	},
}

// durationTypes maps duration types to their YAML schema forms: time.Duration accepts a Go duration string or integer nanoseconds; cutscene.Duration and cues.Duration accept only Go duration strings such as "1.5s".
var durationTypes = map[reflect.Type]*jsonschema.Schema{
	reflect.TypeFor[time.Duration]():     {Types: []jsonschema.Type{jsonschema.TypeString, jsonschema.TypeInteger}},
	reflect.TypeFor[cutscene.Duration](): {Types: []jsonschema.Type{jsonschema.TypeString}},
	reflect.TypeFor[cues.Duration]():     {Types: []jsonschema.Type{jsonschema.TypeString}},
	reflect.TypeFor[social.Duration]():   {Types: []jsonschema.Type{jsonschema.TypeString}},
}

// recipeBookTypes maps duration and per-stack data value types for inventory.RecipeBookDoc.
var recipeBookTypes = map[reflect.Type]*jsonschema.Schema{
	reflect.TypeFor[time.Duration]():       {Types: []jsonschema.Type{jsonschema.TypeString}},
	reflect.TypeFor[inventory.DataValue](): {Types: []jsonschema.Type{jsonschema.TypeNumber, jsonschema.TypeString}},
	reflect.TypeFor[inventory.DataKind](): {
		Types: []jsonschema.Type{jsonschema.TypeString},
		Enum:  []any{string(inventory.DataNumber), string(inventory.DataString)},
	},
}

// durationStringTypes allows a time.Duration written only as a Go duration string such as "250ms", for formats whose loader decodes it with no integer fallback.
var durationStringTypes = map[reflect.Type]*jsonschema.Schema{
	reflect.TypeFor[time.Duration](): {Types: []jsonschema.Type{jsonschema.TypeString}},
}

// schemaFile is one generated schema and the file name it is written under.
type schemaFile struct {
	name   string
	schema *jsonschema.Schema
	data   []byte
}

// generate builds every format's schema, reading descriptions from the package sources under root's pkg/ directory.
func generate(root string) ([]schemaFile, error) {
	files := make([]schemaFile, 0, len(formats))
	for _, f := range formats {
		docs, err := sourcedocs.PackageDocs(filepath.Join(root, "pkg", filepath.FromSlash(f.pkg)))
		if err != nil {
			return nil, err
		}
		for _, extra := range f.docPkgs {
			extraDocs, err := sourcedocs.PackageDocs(filepath.Join(root, "pkg", filepath.FromSlash(extra)))
			if err != nil {
				return nil, err
			}
			for k, v := range extraDocs {
				if _, exists := docs[k]; !exists {
					docs[k] = v
				}
			}
		}
		types := f.types
		if types == nil {
			types = durationTypes
		}
		opts := jsonschema.Options{ID: f.url, Title: f.title, Docs: docs, FieldName: f.fieldName, Types: types}
		var s *jsonschema.Schema
		switch {
		case f.build != nil && f.typ != nil:
			return nil, fmt.Errorf("%s: set either typ or build, not both", f.url)
		case f.build != nil:
			s, err = f.build(opts)
		case f.typ != nil:
			s, err = jsonschema.Reflect(f.typ, opts)
		default:
			return nil, fmt.Errorf("%s: set typ or build", f.url)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.url, err)
		}
		if f.version != 0 {
			vf := f.versionField
			if vf == "" {
				vf = "version"
			}
			v := s.Property(vf)
			if v == nil {
				return nil, fmt.Errorf("%s: no %s property", f.url, vf)
			}
			// The one allowed value lies within the Go type's range, so the type's bounds would only repeat it, as Reflect leaves them out for a const tag.
			v.Const = int64(f.version)
			v.Minimum, v.Maximum = nil, nil
		}
		if conn := s.Definitions["ConnectionDoc"]; conn != nil {
			args := conn.Property("args")
			if args == nil {
				return nil, fmt.Errorf("%s: ConnectionDoc has no args property", f.url)
			}
			// Args is a map[string]any, which Reflect allows any value in, but sceneformat.Validate takes only scalars, so an editor flags the rest as the loader does.
			args.AdditionalProperties = &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeBoolean, jsonschema.TypeNumber, jsonschema.TypeString}}
		}
		if f.url == vehicle3d.TrackSchemaURL {
			gate := s.Definitions["CheckpointGate"]
			if gate == nil {
				return nil, fmt.Errorf("%s: missing CheckpointGate definition", f.url)
			}
			he := gate.Property("halfExtents")
			if he == nil || he.Items == nil {
				return nil, fmt.Errorf("%s: CheckpointGate missing halfExtents.items", f.url)
			}
			zero := 0.0
			he.Items.Minimum = nil
			he.Items.ExclusiveMinimum = &zero
		}
		if f.url == sceneformat.SchemaURLV2 || f.url == sceneformat.SchemaURLV3 {
			// An occluder's "mesh" mode and its model and node fields were added in scene version 4; strip them only from OccluderDoc so ObjectDoc.Model and the occluder's other modes stay.
			if occ := s.Definitions["OccluderDoc"]; occ != nil {
				filtered := occ.Properties[:0]
				for _, p := range occ.Properties {
					if p.Name == "model" || p.Name == "node" {
						continue
					}
					filtered = append(filtered, p)
				}
				occ.Properties = filtered
				mode := occ.Property("mode")
				if mode == nil {
					return nil, fmt.Errorf("%s: OccluderDoc has no mode property", f.url)
				}
				mode.Enum = slices.DeleteFunc(slices.Clone(mode.Enum), func(v any) bool { return v == string(sceneformat.OccluderMesh) })
			}
		}
		if f.url == sceneformat.SchemaURL || f.url == sceneformat.SchemaURLV2 {
			// TilemapDoc.OffsetX and TilemapDoc.OffsetY were added in scene version 3; strip them only from TilemapDoc so CameraFollowDoc.OffsetX/OffsetY remain in v1 and v2.
			if tm := s.Definitions["TilemapDoc"]; tm != nil {
				filtered := tm.Properties[:0]
				for _, p := range tm.Properties {
					if p.Name == "offsetX" || p.Name == "offsetY" {
						continue
					}
					filtered = append(filtered, p)
				}
				tm.Properties = filtered
			}
			// Publish reusable component shape field definitions (Point, Rect, Circle, Polygon) in scene schemas.
			if s.Definitions == nil {
				s.Definitions = make(map[string]*jsonschema.Schema)
			}
			for _, st := range []struct {
				name string
				typ  reflect.Type
			}{
				{"Point", reflect.TypeFor[sceneformat.Point]()},
				{"Rect", reflect.TypeFor[sceneformat.Rect]()},
				{"Circle", reflect.TypeFor[sceneformat.Circle]()},
			} {
				sub, err := jsonschema.Reflect(st.typ, jsonschema.Options{Docs: docs})
				if err != nil {
					return nil, fmt.Errorf("%s: %s: %w", f.url, st.name, err)
				}
				sub.Schema = ""
				s.Definitions[st.name] = sub
			}
			s.Definitions["Polygon"] = &jsonschema.Schema{
				Description: "Polygon is a list of 2D points in an object's local coordinate space, used by FieldPolygon component fields.",
				Types:       []jsonschema.Type{jsonschema.TypeArray},
				Items:       &jsonschema.Schema{Ref: "#/definitions/Point"},
			}
		}
		if f.url == sceneformat.SchemaURL || f.url == sceneformat.SchemaURLV2 || f.url == sceneformat.SchemaURLV3 || f.url == sceneformat.SchemaURLV4 {
			if s.Definitions == nil {
				s.Definitions = make(map[string]*jsonschema.Schema)
			}
			s.Definitions["ObjectRef"] = &jsonschema.Schema{
				Description: "Object ID in the same scene (relative ID inside an instanced scene), used by FieldObject component fields.",
				Types:       []jsonschema.Type{jsonschema.TypeString},
			}
			s.Definitions["SceneRef"] = &jsonschema.Schema{
				Description: "Project-relative path to a .scene.yaml file, used by FieldScene component fields.",
				Types:       []jsonschema.Type{jsonschema.TypeString},
			}
			s.Definitions["ResourceRef"] = &jsonschema.Schema{
				Description: "Project-relative path to a resource file, used by FieldResource component fields.",
				Types:       []jsonschema.Type{jsonschema.TypeString},
			}
			for _, defName := range []string{"ObjectDoc", "ObjectOverride"} {
				if def := s.Definitions[defName]; def != nil {
					if lims := def.Property("limits"); lims != nil {
						*lims = *sceneformat.TransformLimitsSchema(lims.Description, "#/definitions/TransformLimit")
					}
				}
			}
			if obj := s.Definitions["ObjectDoc"]; obj != nil {
				if comps := obj.Property("components"); comps != nil {
					if s.Definitions == nil {
						s.Definitions = make(map[string]*jsonschema.Schema)
					}
					s.Definitions["Light2DComponent"] = sceneformat.ComponentTypeSchema(sceneformat.Light2DComponent())
					comps.Properties = append(comps.Properties, jsonschema.Property{
						Name: sceneformat.Light2DComponentName,
						Schema: &jsonschema.Schema{
							Description: sceneformat.Light2DComponent().Doc,
							AllOf:       []*jsonschema.Schema{{Ref: "#/definitions/Light2DComponent"}},
						},
					})
					s.Definitions["Occluder2DComponent"] = sceneformat.ComponentTypeSchema(sceneformat.Occluder2DComponent())
					comps.Properties = append(comps.Properties, jsonschema.Property{
						Name: sceneformat.Occluder2DComponentName,
						Schema: &jsonschema.Schema{
							Description: sceneformat.Occluder2DComponent().Doc,
							AllOf:       []*jsonschema.Schema{{Ref: "#/definitions/Occluder2DComponent"}},
						},
					})
					s.Definitions["NavRegion2DComponent"] = sceneformat.ComponentTypeSchema(sceneformat.NavRegion2DComponent())
					comps.Properties = append(comps.Properties, jsonschema.Property{
						Name: sceneformat.NavRegion2DComponentName,
						Schema: &jsonschema.Schema{
							Description: sceneformat.NavRegion2DComponent().Doc,
							AllOf:       []*jsonschema.Schema{{Ref: "#/definitions/NavRegion2DComponent"}},
						},
					})
					s.Definitions["NavObstacle2DComponent"] = sceneformat.ComponentTypeSchema(sceneformat.NavObstacle2DComponent())
					comps.Properties = append(comps.Properties, jsonschema.Property{
						Name: sceneformat.NavObstacle2DComponentName,
						Schema: &jsonschema.Schema{
							Description: sceneformat.NavObstacle2DComponent().Doc,
							AllOf:       []*jsonschema.Schema{{Ref: "#/definitions/NavObstacle2DComponent"}},
						},
					})
					s.Definitions["NavLinkComponent"] = sceneformat.ComponentTypeSchema(sceneformat.NavLinkComponent())
					comps.Properties = append(comps.Properties, jsonschema.Property{
						Name: sceneformat.NavLinkComponentName,
						Schema: &jsonschema.Schema{
							Description: sceneformat.NavLinkComponent().Doc,
							AllOf:       []*jsonschema.Schema{{Ref: "#/definitions/NavLinkComponent"}},
						},
					})
					s.Definitions["Line2DComponent"] = sceneformat.ComponentTypeSchema(sceneformat.Line2DComponent())
					comps.Properties = append(comps.Properties, jsonschema.Property{
						Name: sceneformat.Line2DComponentName,
						Schema: &jsonschema.Schema{
							Description: sceneformat.Line2DComponent().Doc,
							AllOf:       []*jsonschema.Schema{{Ref: "#/definitions/Line2DComponent"}},
						},
					})
					s.Definitions["Polygon2DComponent"] = sceneformat.ComponentTypeSchema(sceneformat.Polygon2DComponent())
					comps.Properties = append(comps.Properties, jsonschema.Property{
						Name: sceneformat.Polygon2DComponentName,
						Schema: &jsonschema.Schema{
							Description: sceneformat.Polygon2DComponent().Doc,
							AllOf:       []*jsonschema.Schema{{Ref: "#/definitions/Polygon2DComponent"}},
						},
					})
					s.Definitions["TilingSpriteComponent"] = sceneformat.ComponentTypeSchema(sceneformat.TilingSpriteComponent())
					comps.Properties = append(comps.Properties, jsonschema.Property{
						Name: sceneformat.TilingSpriteComponentName,
						Schema: &jsonschema.Schema{
							Description: sceneformat.TilingSpriteComponent().Doc,
							AllOf:       []*jsonschema.Schema{{Ref: "#/definitions/TilingSpriteComponent"}},
						},
					})
					s.Definitions["NineSliceComponent"] = sceneformat.ComponentTypeSchema(sceneformat.NineSliceComponent())
					comps.Properties = append(comps.Properties, jsonschema.Property{
						Name: sceneformat.NineSliceComponentName,
						Schema: &jsonschema.Schema{
							Description: sceneformat.NineSliceComponent().Doc,
							AllOf:       []*jsonschema.Schema{{Ref: "#/definitions/NineSliceComponent"}},
						},
					})
					s.Definitions["TimerComponent"] = sceneformat.ComponentTypeSchema(sceneformat.TimerComponent())
					comps.Properties = append(comps.Properties, jsonschema.Property{
						Name: sceneformat.TimerComponentName,
						Schema: &jsonschema.Schema{
							Description: sceneformat.TimerComponent().Doc,
							AllOf:       []*jsonschema.Schema{{Ref: "#/definitions/TimerComponent"}},
						},
					})
					for _, bt := range []struct {
						defName string
						ct      sceneformat.ComponentType
					}{
						{"BulletComponent", sceneformat.BulletComponent()},
						{"SineComponent", sceneformat.SineComponent()},
						{"RotateComponent", sceneformat.RotateComponent()},
						{"OrbitComponent", sceneformat.OrbitComponent()},
						{"MoveToComponent", sceneformat.MoveToComponent()},
						{"WrapComponent", sceneformat.WrapComponent()},
						{"BoundComponent", sceneformat.BoundComponent()},
						{"DestroyOutsideComponent", sceneformat.DestroyOutsideComponent()},
						{"FadeComponent", sceneformat.FadeComponent()},
						{"FlashComponent", sceneformat.FlashComponent()},
						{"Path2DComponent", sceneformat.Path2DComponent()},
						{"PathFollow2DComponent", sceneformat.PathFollow2DComponent()},
						{"PlatformComponent", sceneformat.PlatformComponent()},
						{"EightDirectionComponent", sceneformat.EightDirectionComponent()},
						{"TileMovementComponent", sceneformat.TileMovementComponent()},
						{"CarComponent", sceneformat.CarComponent()},
						{"DragDropComponent", sceneformat.DragDropComponent()},
						{"TurretComponent", sceneformat.TurretComponent()},
						{"LineOfSightComponent", sceneformat.LineOfSightComponent()},
						{"PathAgentComponent", sceneformat.PathAgentComponent()},
						{"VCamComponent", sceneformat.VCamComponent()},
						{"VCamTriggerComponent", sceneformat.VCamTriggerComponent()},
						{"SoundComponent", sceneformat.SoundComponent()},
						{"AudioListener2DComponent", sceneformat.AudioListener2DComponent()},
						{"MapEventComponent", sceneformat.MapEventComponent()},
						{"Body2DComponent", sceneformat.Body2DComponent()},
						{"Collider2DComponent", sceneformat.Collider2DComponent()},
						{"Trigger2DComponent", sceneformat.Trigger2DComponent()},
						{"Joint2DComponent", sceneformat.Joint2DComponent()},
						{"Joint3DComponent", sceneformat.Joint3DComponent()},
						{"CollisionIgnore3DComponent", sceneformat.CollisionIgnore3DComponent()},
						{"Cloth3DComponent", sceneformat.Cloth3DComponent()},
						{"Ragdoll3DComponent", sceneformat.Ragdoll3DComponent()},
						{"RagdollBone3DComponent", sceneformat.RagdollBone3DComponent()},
						{"ScriptComponent", sceneformat.ScriptComponent()},
						{"OnScreenComponent", sceneformat.OnScreenComponent()},
						{"RemoteTransform2DComponent", sceneformat.RemoteTransform2DComponent()},
						{"GLTFAnimationComponent", sceneformat.GLTFAnimationComponent()},
					} {
						s.Definitions[bt.defName] = sceneformat.ComponentTypeSchema(bt.ct)
						comps.Properties = append(comps.Properties, jsonschema.Property{
							Name: bt.ct.Name,
							Schema: &jsonschema.Schema{
								Description: bt.ct.Doc,
								AllOf:       []*jsonschema.Schema{{Ref: "#/definitions/" + bt.defName}},
							},
						})
					}
				}
			}
		}
		if f.url == sceneformat.SchemaURLV4 {
			if ssao := s.Definitions["SSAODoc"]; ssao != nil {
				if samples := ssao.Property("samples"); samples != nil {
					minSamples, maxSamples := float64(4), float64(16)
					*samples = jsonschema.Schema{
						Description: samples.Description,
						OneOf: []*jsonschema.Schema{
							{Types: []jsonschema.Type{jsonschema.TypeInteger}, Const: 0},
							{Types: []jsonschema.Type{jsonschema.TypeInteger}, Minimum: &minSamples, Maximum: &maxSamples},
						},
					}
				}
			}
		}
		if f.url == tilemap.TilesetSchemaURL || f.url == tilemap.TilesetSchemaURLV2 {
			// Properties are map[string]any, which Reflect allows any value in, but tilemap.ValidateTileset takes only scalars, so an editor flags the rest as the loader does.
			scalar := &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeBoolean, jsonschema.TypeNumber, jsonschema.TypeString}}
			props := []*jsonschema.Schema{s.Property("properties")}
			for _, def := range []string{"TileDoc", "TileShapeDoc"} {
				d := s.Definitions[def]
				if d == nil {
					return nil, fmt.Errorf("%s: no %s definition", f.url, def)
				}
				props = append(props, d.Property("properties"))
			}
			for _, p := range props {
				if p == nil {
					return nil, fmt.Errorf("%s: a properties field is missing", f.url)
				}
				p.AdditionalProperties = scalar
			}
		}
		if f.url == liveops.AdsSchemaURL {
			placement := s.Definitions["AdPlacement"]
			if placement == nil {
				return nil, fmt.Errorf("%s: no AdPlacement definition", f.url)
			}
			placement.OneOf = []*jsonschema.Schema{
				{Required: []string{"unitId"}},
				{Required: []string{"units"}},
			}
			if units := placement.Property("units"); units != nil && units.AdditionalProperties != nil {
				minLen := 1
				units.AdditionalProperties.MinLength = &minLen
			}
		}
		if f.url == modding.SchemaURL {
			if !slices.Contains(s.Required, "entry") {
				s.Required = append(s.Required, "entry")
			}
		}
		if f.url == modding.SchemaURLV2 {
			if plats := s.Property("platforms"); plats != nil && plats.Items != nil {
				supported := modding.SupportedPlatforms()
				enum := make([]any, len(supported))
				for i, p := range supported {
					enum[i] = p
				}
				plats.Items.Enum = enum
			}
		}
		if f.url == flow.MapEventSchemaURL {
			if scDef := s.Definitions["SetCommand"]; scDef != nil {
				if val := scDef.Property("value"); val != nil {
					*val = jsonschema.Schema{
						Description: val.Description,
						Types:       []jsonschema.Type{jsonschema.TypeBoolean, jsonschema.TypeInteger, jsonschema.TypeNumber, jsonschema.TypeString},
					}
				}
			}
			if ccDef := s.Definitions["CallCommand"]; ccDef != nil {
				if args := ccDef.Property("args"); args != nil {
					args.AdditionalProperties = &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeBoolean, jsonschema.TypeNumber, jsonschema.TypeString}}
				}
			}
		}
		if f.url == ai.BTSchemaURL {
			btValSchema := func(desc string) *jsonschema.Schema {
				return &jsonschema.Schema{
					Description: desc,
					Types:       []jsonschema.Type{jsonschema.TypeBoolean, jsonschema.TypeNumber, jsonschema.TypeString, jsonschema.TypeArray},
					Items:       &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeNumber}},
				}
			}
			if params := s.Property("params"); params != nil {
				params.AdditionalProperties = btValSchema("")
			}
			if keyDef := s.Definitions["BTBlackboardKeyDoc"]; keyDef != nil {
				if def := keyDef.Property("default"); def != nil {
					*def = *btValSchema(def.Description)
				}
			}
			if nodeDef := s.Definitions["BTNodeDoc"]; nodeDef != nil {
				if val := nodeDef.Property("value"); val != nil {
					*val = *btValSchema(val.Description)
				}
				if params := nodeDef.Property("params"); params != nil {
					params.AdditionalProperties = btValSchema("")
				}
			}
		}
		if f.url == deck.CardSetSchemaURL {
			def := s.Definitions["Definition"]
			if def == nil || def.Property("target") == nil || s.Definitions["Effect"] == nil || s.Definitions["Effect"].Property("op") == nil {
				return nil, fmt.Errorf("%s: the target or op field is missing", f.url)
			}
			targets := []any{""}
			for _, t := range deck.Targets() {
				targets = append(targets, t)
			}
			def.Property("target").Enum = targets
			var ops []any
			for _, op := range deck.Operations() {
				ops = append(ops, op)
			}
			s.Definitions["Effect"].Property("op").Enum = ops
			if cost := def.Property("cost"); cost != nil {
				zero := 0.0
				cost.Minimum = &zero
			}
			if !slices.Contains(def.Required, "id") {
				def.Required = append(def.Required, "id")
			}
		}
		if f.url == stats.SchemaURLV1 || f.url == stats.SchemaURLV2 {
			if mod := s.Definitions["Modifier"]; mod != nil {
				if op := mod.Property("op"); op != nil {
					op.Enum = []any{string(stats.OpAdd), string(stats.OpMul), string(stats.OpOverride)}
				}
			}
			effectDef := "Effect"
			if f.url == stats.SchemaURLV1 {
				effectDef = "v1Effect"
			}
			if effect := s.Definitions[effectDef]; effect != nil {
				if kind := effect.Property("kind"); kind != nil {
					kind.Enum = []any{string(stats.EffectInstant), string(stats.EffectTimed), string(stats.EffectInfinite)}
				}
			}
			if f.url == stats.SchemaURLV2 {
				if stacking := s.Definitions["Stacking"]; stacking != nil {
					if by := stacking.Property("by"); by != nil {
						by.Enum = []any{string(stats.StackByTarget), string(stats.StackBySource)}
					}
					if onReapply := stacking.Property("onReapply"); onReapply != nil {
						onReapply.Enum = []any{string(stats.ReapplyRefresh), string(stats.ReapplyExtend), string(stats.ReapplyKeep), string(stats.ReapplySeparate)}
					}
					if atLimit := stacking.Property("atLimit"); atLimit != nil {
						atLimit.Enum = []any{string(stats.AtLimitRefuse), string(stats.AtLimitReapply)}
					}
					if period := stacking.Property("period"); period != nil {
						period.Enum = []any{string(stats.PeriodKeep), string(stats.PeriodReset)}
					}
					if onExpire := stacking.Property("onExpire"); onExpire != nil {
						onExpire.Enum = []any{string(stats.ExpireAll), string(stats.ExpireOne)}
					}
				}
				if s.Definitions == nil {
					s.Definitions = make(map[string]*jsonschema.Schema)
				}
				s.Definitions["QueryDoc"] = queryDocSchema()
			}
		}
		if f.url == playtest.SchemaURL {
			if botDef := s.Definitions["BotConfig"]; botDef != nil {
				if params := botDef.Property("params"); params != nil {
					params.AdditionalProperties = &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeBoolean, jsonschema.TypeNumber, jsonschema.TypeString}}
				}
			}
		}
		if f.url == gameui.ScreenSchemaURL || f.url == gameui.ScreenSchemaURLV2 {
			deviceEnum := []any{
				string(gameui.DevicePhone),
				string(gameui.DeviceTablet),
				string(gameui.DeviceDesktop),
				string(gameui.DeviceUltrawide),
			}
			if nodeDef := s.Definitions["ScreenNodeDoc"]; nodeDef != nil {
				if f.url == gameui.ScreenSchemaURL && !slices.Contains(nodeDef.Required, "type") {
					nodeDef.Required = append(nodeDef.Required, "type")
				}
				if dc := nodeDef.Property("deviceClasses"); dc != nil && dc.Items != nil {
					dc.Items.Enum = deviceEnum
				}
			}
			if ovDef := s.Definitions["ScreenNodeOverride"]; ovDef != nil {
				if dc := ovDef.Property("deviceClasses"); dc != nil && dc.Items != nil {
					dc.Items.Enum = deviceEnum
				}
			}
		}
		if f.url == animclip.StateMachineSchemaURL {
			if paramDef := s.Definitions["ParamDoc"]; paramDef != nil {
				if def := paramDef.Property("default"); def != nil {
					*def = jsonschema.Schema{
						Description: def.Description,
						Types:       []jsonschema.Type{jsonschema.TypeBoolean, jsonschema.TypeNumber},
					}
				}
			}
		}
		if f.url == project.SchemaURL {
			if capsDef := s.Definitions["AssetCaps"]; capsDef != nil {
				for _, propName := range []string{"main", "total"} {
					if p := capsDef.Property(propName); p != nil {
						p.Types = []jsonschema.Type{jsonschema.TypeInteger, jsonschema.TypeString}
					}
				}
			}
		}
		if f.url == pluginmanifest.SchemaURL {
			if p := s.Property("platforms"); p != nil && p.Items != nil {
				p.Items.Enum = make([]any, 0, len(pluginmanifest.Platforms)+1)
				p.Items.Enum = append(p.Items.Enum, pluginmanifest.PlatformAll)
				for _, plat := range pluginmanifest.Platforms {
					p.Items.Enum = append(p.Items.Enum, plat)
				}
			}
		}
		data, err := s.Marshal()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.url, err)
		}
		files = append(files, schemaFile{name: path.Base(f.url), schema: s, data: data})
	}
	return files, nil
}

// generateDocs returns docs.json for pkg/jsonschema/schemadocs: the doc comments of every package a format reads them from, its pkg and its docPkgs, keyed by its path under pkg/, so a program built without the source tree describes the schemas as the published ones do.
func generateDocs(root string) ([]byte, error) {
	all := map[string]map[string]string{}
	for _, f := range formats {
		for _, pkg := range append([]string{f.pkg}, f.docPkgs...) {
			if _, ok := all[pkg]; ok {
				continue
			}
			docs, err := sourcedocs.PackageDocs(filepath.Join(root, "pkg", filepath.FromSlash(pkg)))
			if err != nil {
				return nil, err
			}
			all[pkg] = docs
		}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "\t")
	if err := enc.Encode(all); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func run(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("gameschema", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "the repository root directory, whose pkg/ sources describe the schemas")
	out := fs.String("out", filepath.Join("docs", "public", "schemas"), "directory the schemas are written to")
	docsOut := fs.String("docs", "", "file the doc comments the schemas are described with are written to, for package schemadocs to embed (default pkg/jsonschema/schemadocs/docs.json under -root)")
	check := fs.Bool("check", false, "verify that -out holds exactly the generated schemas, and -docs the generated doc comments, without modifying them")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments %q", fs.Args())
	}
	files, err := generate(*root)
	if err != nil {
		return err
	}
	docs, err := generateDocs(*root)
	if err != nil {
		return err
	}
	if *docsOut == "" {
		*docsOut = filepath.Join(*root, "pkg", "jsonschema", "schemadocs", "docs.json")
	}
	if *check {
		schemasErr := checkDir(*out, files)
		var docsErr error
		if got, err := os.ReadFile(*docsOut); err != nil || !bytes.Equal(got, docs) {
			docsErr = fmt.Errorf("%s is out of date (run go run ./tools/gameschema from the repository root)", *docsOut)
		}
		return errors.Join(schemasErr, docsErr)
	}
	if err := os.WriteFile(*docsOut, docs, 0o644); err != nil {
		return err
	}
	fmt.Fprintln(stdout, *docsOut)
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	for _, f := range files {
		p := filepath.Join(*out, f.name)
		if err := os.WriteFile(p, f.data, 0o644); err != nil {
			return err
		}
		fmt.Fprintln(stdout, p)
	}
	return nil
}

// keptSchemas names the published schemas gameschema no longer generates, whose files stay as they are because documents already name their addresses: NSGo Launcher's plugin manifest, whose Go types moved to github.com/nsgo-dev/nsgo-launcher.
var keptSchemas = []string{"launcher-plugin.v1.json"}

// checkDir reports every schema in dir that is missing or differs from its generated form, and every .json file in dir that gameschema neither generates nor keeps.
func checkDir(dir string, files []schemaFile) error {
	var problems []string
	want := make([]string, 0, len(files))
	for _, f := range files {
		want = append(want, f.name)
		got, err := os.ReadFile(filepath.Join(dir, f.name))
		switch {
		case errors.Is(err, os.ErrNotExist):
			problems = append(problems, f.name+" is missing")
		case err != nil:
			return err
		case !bytes.Equal(got, f.data):
			problems = append(problems, f.name+" differs from the Go types")
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".json") && !slices.Contains(want, e.Name()) && !slices.Contains(keptSchemas, e.Name()) {
			problems = append(problems, e.Name()+" is not generated by gameschema; remove it")
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("schemas in %s are out of date (run go run ./tools/gameschema from the repository root):\n%s", dir, strings.Join(problems, "\n"))
	}
	return nil
}
