package refs

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"go.yaml.in/yaml/v3"
)

// FileKind is what Scan read a file as.
type FileKind string

const (
	// KindProject is a game.yaml project file.
	KindProject FileKind = "project"
	// KindScene is a sceneformat scene document.
	KindScene FileKind = "scene"
	// KindPrefab is a prefab YAML document (*.prefab.yaml or *.prefab.yml).
	KindPrefab FileKind = "prefab"
	// KindDataTable is a YAML data table whose rows reference project files.
	KindDataTable FileKind = "data_table"
	// KindScreen is a gameui *.screen.yaml HUD or menu screen document.
	KindScreen FileKind = "screen"
	// KindStringTable is a versioned YAML localization string table (l10n.StringTable).
	KindStringTable FileKind = "string_table"
	// KindAssetManifest is a versioned YAML localized asset manifest (l10n.AssetManifest).
	KindAssetManifest FileKind = "asset_manifest"
	// KindResource is a resource file.
	KindResource FileKind = "resource"
	// KindTiled is a Tiled map (.tmj) or tileset (.tsj).
	KindTiled FileKind = "tiled"
	// KindLDtk is an LDtk project (.ldtk).
	KindLDtk FileKind = "ldtk"
	// KindTileset is a YAML tileset (*.tileset.yaml, tilemap.TilesetDoc).
	KindTileset FileKind = "tileset"
	// KindTerrain is a YAML 3D terrain definition (*.terrain.yaml, world3d.TerrainDoc).
	KindTerrain FileKind = "terrain"
	// KindAtlas is a sprite atlas: a JSON file with top-level frames and meta objects, as TexturePacker and Aseprite write it.
	KindAtlas FileKind = "atlas"
	// KindGLTF is a glTF 2.0 model in JSON form (.gltf), whose buffers and images may be separate files.
	KindGLTF FileKind = "gltf"
	// KindSDFFont is a signed-distance-field font a label3d names (.fnt BMFont in text or XML, or .json from msdf-atlas-gen or in BMFont's JSON form), whose page images are separate files.
	KindSDFFont FileKind = "sdf_font"
	// KindCutscene is a cutscene file (*.cutscene.yaml or *.cutscene.yml).
	KindCutscene FileKind = "cutscene"
	// KindGridMap is a world3d GridMap YAML file (*.gridmap.yaml or *.gridmap.yml), which references a glTF mesh library.
	KindGridMap FileKind = "gridmap"
	// KindStates is a *.states.yaml sprite animation state machine file.
	KindStates FileKind = "states"
	// KindLightmaps is a *.lightmaps.yaml baked scene lightmap sidecar file.
	KindLightmaps FileKind = "lightmaps"
	// KindVoxel is a voxel world file (*.voxel.yaml or *.voxel.yml), whose materials name material files relative to it.
	KindVoxel FileKind = "voxel"
)

// Fields name what a reference is, in Ref.Field and in messages. A reference in game.yaml has the Field project.PathRefs gives it, such as project.FieldAtlasIn; the two autoload ones are repeated here.
const (
	FieldAutoloadScene       = project.FieldAutoloadScene
	FieldAutoloadResource    = project.FieldAutoloadResource
	FieldInherits            = "inherits"
	FieldDataLayer           = "data layer"
	FieldNavMesh             = "navigation mesh"
	FieldLightmaps           = "lightmaps"
	FieldLightmapAtlas       = "lightmap atlas"
	FieldLightmapDirectional = "lightmap directional atlas"
	FieldLightmapUV2Buffer   = "lightmap uv2 buffer"
	FieldScene               = "scene"
	FieldPrefab              = "prefab"
	FieldDataTable           = "data table"
	FieldMaterial            = "material"
	FieldShaderGraph         = "shaderGraph"
	FieldModel               = "model"
	FieldGridMap             = "grid map"
	FieldTerrain             = "terrain"
	FieldMeshLibrary         = "mesh library"
	FieldStates              = "states"
	FieldClip                = "clip"
	FieldParticles           = "particles"
	FieldParticles3D         = "particles3d"
	FieldSkyHDR              = "sky hdr"
	FieldColorLUT            = "color lut"
	FieldReflectionProbe     = "reflection probe cubemap"
	FieldLightProbeGrid      = "light probe grid"
	FieldLightProjector      = "light projector"
	FieldFogVolumeGrid       = "fog volume grid"
	FieldCSGFont             = "csg text font"
	FieldOccluderModel       = "occluder model"
	FieldLabel3DFont         = "label3d font"
	FieldSprite3DTexture     = "sprite3d texture"
	FieldFontPage            = "font page"
	FieldTilemapSource       = "tilemap source"
	FieldTilesetFile         = "tileset file"
	// FieldSceneTile is a scene file path referenced by a YAML tileset's scenes[*].scene entry.
	FieldSceneTile           = "scene tile"
	FieldTexture             = "texture"
	FieldExternalTileset     = "external tileset"
	FieldTilesetImage        = "tileset image"
	FieldTileImage           = "tile image"
	FieldImageLayer          = "image layer"
	FieldLevelBackground     = "level background"
	FieldExternalLevel       = "external level"
	FieldAtlasImage          = "atlas image"
	FieldModelBuffer         = "model buffer"
	FieldModelImage          = "model image"
	FieldCutsceneSource      = "cutscene source"
	FieldCutsceneAudio       = "cutscene audio"
	FieldCutsceneAnimation   = "cutscene animation"
	FieldCutsceneNested      = "cutscene nested"
	FieldCutsceneParticles   = "cutscene particles"
	FieldCutsceneParticles3D = "cutscene particles3d"
	// FieldCutsceneGLTFSource is the glTF file an animation clip's gltfSource names, holding the clip it retargets.
	FieldCutsceneGLTFSource = "cutscene gltfSource"
	// FieldCutsceneBoneMap is a bone map file an animation clip names in sourceBoneMap or boneMap.
	FieldCutsceneBoneMap = "cutscene bone map"
	// FieldCutsceneTarget is a scene object ID a cutscene names in a track's or a clip's target (CutsceneObjectRef).
	FieldCutsceneTarget = "cutscene target"
	// FieldCutscenePath is a Path3D scene object ID a cutscene clip names in path (CutsceneObjectRef).
	FieldCutscenePath = "cutscene path"
	// FieldCutsceneIKUpper is the scene object ID an ik track names in upper (CutsceneObjectRef).
	FieldCutsceneIKUpper = "cutscene ik upper"
	// FieldCutsceneIKLower is the scene object ID an ik track names in lower (CutsceneObjectRef).
	FieldCutsceneIKLower = "cutscene ik lower"
	// FieldCutsceneIKEnd is the scene object ID an ik track names in end (CutsceneObjectRef).
	FieldCutsceneIKEnd = "cutscene ik end"
	// FieldCutsceneIKLimit is the scene object ID an ik track names in limits[].joint.
	FieldCutsceneIKLimit = "cutscene ik limit"
	// FieldCutsceneIKPoleTarget is the scene object ID an ik track clip names in poleTarget.
	FieldCutsceneIKPoleTarget = "cutscene ik poleTarget"
	// FieldCutsceneIKChain is a scene object ID an ik track names in chain (CutsceneObjectRef).
	FieldCutsceneIKChain = "cutscene ik chain"
	// FieldCutsceneSplineIKChain is a scene object ID a splineik track names in chain (CutsceneObjectRef).
	FieldCutsceneSplineIKChain = "cutscene splineik chain"
	// FieldCutsceneParent is the scene object ID a parent track clip names in parent (CutsceneObjectRef).
	FieldCutsceneParent = "cutscene parent"
	// FieldCutsceneSpringRoot is the scene object ID a spring track names in root (CutsceneObjectRef).
	FieldCutsceneSpringRoot = "cutscene spring root"
	// FieldCutsceneSpringTip is the scene object ID a spring track names in tip (CutsceneObjectRef).
	FieldCutsceneSpringTip = "cutscene spring tip"
	// FieldCutsceneSpringCollider is a scene object ID a spring track names in spring.colliders[].object (CutsceneObjectRef).
	FieldCutsceneSpringCollider = "cutscene spring collider"
	// FieldCutsceneStretchObject is the scene object ID a stretch track names in object (CutsceneObjectRef).
	FieldCutsceneStretchObject = "cutscene stretch object"
	// FieldMusicSource is a single-track audio path referenced by a music resource clip.
	FieldMusicSource = "music source"
	// FieldMusicStem is a synchronized stem audio path referenced by a music resource clip.
	FieldMusicStem = "music stem"
	// FieldSoundBlendSource is a looping layer's audio path referenced by a soundBlend resource.
	FieldSoundBlendSource = "sound blend source"
	// FieldVoxelMaterial is a material file a voxel world names in materials[].path, relative to the world file.
	FieldVoxelMaterial = "voxel material"
	// FieldSkeletalRig is a .skel.yaml rig path referenced by an object's "skeletal" component.
	FieldSkeletalRig = "skeletal rig"
	// FieldSound is a sound resource or audio path referenced by an object's sound emitter or "sound" component.
	FieldSound = "sound"
	// FieldComponentScene is a .scene.yaml path referenced by a component's FieldScene field.
	FieldComponentScene = "component scene"
	// FieldComponentResource is a resource file path referenced by a component's FieldResource field.
	FieldComponentResource = "component resource"
	// FieldScreen is a *.screen.yaml fragment path referenced by a *.screen.yaml node.
	FieldScreen = "screen"
	// FieldScreenSprite is a sprite image or atlas path referenced by a *.screen.yaml node.
	FieldScreenSprite = "sprite"
	// FieldScreenAnimation is an animation clip path referenced in a *.screen.yaml animations map.
	FieldScreenAnimation = "animation"
	// FieldScreenTheme is the *.theme.yaml path a *.screen.yaml names in theme.
	FieldScreenTheme = "theme"
	// FieldThemeImage is an image path a theme resource's image style box names.
	FieldThemeImage = "theme image"
	// FieldTextKey is a localization text key referenced by a *.screen.yaml node.
	FieldTextKey = "text key"
	// FieldDataTableTextKey is a localization text key referenced by a registered data table `textkey` column cell.
	FieldDataTableTextKey = "data table text key"
	// FieldStringKey is a localization string entry key in a YAML string table.
	FieldStringKey = "string key"
	// FieldPluralKey is a localization plural entry key in a YAML string table.
	FieldPluralKey = "plural key"
	// FieldAssetVariant is a per-locale variant file path in a localized asset manifest (l10n.AssetManifest).
	FieldAssetVariant = "asset variant"
	// FieldTagDef is a gameplay tag name declared in a tag registry file.
	FieldTagDef = "tag definition"
	// FieldItemTag is a gameplay tag on an inventory item definition.
	FieldItemTag = "item tag"
	// FieldCardSlotAccept is a gameplay tag accepted by a card board slot.
	FieldCardSlotAccept = "card slot accepts tag"
	// FieldCueTag is a gameplay tag bound to a presentation cue.
	FieldCueTag = "cue tag"
	// FieldEffectTag is a gameplay tag identifying a stats effect.
	FieldEffectTag = "effect tag"
	// FieldEffectGrantTag is a gameplay tag granted by a stats effect.
	FieldEffectGrantTag = "effect grant tag"
	// FieldEffectImmuneTag is a gameplay tag a stats effect grants immunity to.
	FieldEffectImmuneTag = "effect immune tag"
	// FieldEffectCue is a gameplay cue tag fired by a stats effect.
	FieldEffectCue = "effect cue"
	// FieldAbilityTag is a gameplay tag on an ability definition.
	FieldAbilityTag = "ability tag"
	// FieldAbilityCue is a gameplay cue tag fired by an ability definition.
	FieldAbilityCue = "ability cue"
	// FieldTagQuery is a gameplay tag referenced inside a tag query YAML document.
	FieldTagQuery         = "tag query"
	FieldTerrainHeightmap = "terrain heightmap"
	FieldTerrainSplatMap  = "terrain splat map"
	FieldTerrainWeightMap = "terrain weight map"
	FieldTerrainTexture   = "terrain texture"
	FieldTerrainMesh      = "terrain foliage mesh"
	FieldTerrainDensity   = "terrain density map"
	// FieldParameterAsset is an asset path supplied as a scene parameter default or instance/inheriting parameter value.
	FieldParameterAsset = "parameter asset"
	// FieldParameterBind is a reusable scene parameter binding to an inner object ID.
	FieldParameterBind = "parameter bind"
	// FieldGoEmbed is an asset or directory embedded by a Go //go:embed directive.
	FieldGoEmbed = "go:embed"
)

// ParameterBindRef is one binding of a reusable scene parameter to an object field in a scene file.
type ParameterBindRef struct {
	// File is the slash-separated path of the scene file that declares the parameter.
	File string
	// Line and Column are where the bound object ID is written in File (both 1-based).
	Line, Column int
	// Parameter is the declared parameter's name.
	Parameter string
	// Object is the bound object ID inside File.
	Object string
	// Component optionally names the bound component.
	Component string
	// Property optionally names the bound property.
	Property string
	// Field is the bound field name.
	Field string

	span span
}

// CutsceneObjectRef is one scene object ID a timeline cutscene names: a track's or clip's target, a clip's Path3D path, or an ik track's upper, lower, end and chain entries.
type CutsceneObjectRef struct {
	// File is the slash-separated path of the cutscene file.
	File string
	// Line and Column are where the object ID is written in File (both 1-based).
	Line, Column int
	// Scene is the cutscene's scene path as File writes it, or "" when it names none.
	Scene string
	// Field says what the ID is: FieldCutsceneTarget, FieldCutscenePath, FieldCutsceneIKUpper, FieldCutsceneIKLower, FieldCutsceneIKEnd, FieldCutsceneIKLimit, FieldCutsceneIKPoleTarget, FieldCutsceneIKChain, FieldCutsceneSplineIKChain, FieldCutsceneParent, FieldCutsceneSpringRoot, FieldCutsceneSpringTip, FieldCutsceneSpringCollider or FieldCutsceneStretchObject.
	Field string
	// Object is the scene object ID.
	Object string
}

// TextKeyRef is one occurrence of a localization text key in a project file: a screen node's key reference, a registered data table `textkey` cell, or a string table's key definition.
type TextKeyRef struct {
	// File is the slash-separated path of the file that holds the key.
	File string
	// Line and Column are where the key is written in File (both 1-based).
	Line, Column int
	// Field says what the occurrence is: FieldTextKey, FieldDataTableTextKey, FieldStringKey, or FieldPluralKey.
	Field string
	// Key is the localization key string (for example "hud.hint.lever").
	Key string
	// NodeID is the screen node ID when the occurrence is in a screen file, or empty in a string table or data table.
	NodeID string

	span span
}

// Ref is one reference from a file to another.
type Ref struct {
	// File is the slash-separated path of the file that holds the reference.
	File string
	// Line and Column are where its value is written in File, both counting from 1 and Column in characters.
	Line, Column int
	// Field says what the reference is, one of the Field constants, such as FieldMaterial, or in game.yaml one of package project's.
	Field string
	// Value is the path as File writes it.
	Value string
	// Target is the slash-separated path of the file Value names, or "" when Value cannot name a file in the scanned directory: an absolute path, a URI, a path with backslashes or one leading outside it.
	Target string
	// FromFile reports whether Value is relative to File's directory, as Tiled and LDtk write paths, rather than to the project root.
	FromFile bool
	// Dir reports whether Value names a folder rather than a file, as an assets target's in may in game.yaml.
	Dir bool
	// Output reports whether Value names what a tool writes, such as an assets target's out in game.yaml, which need not exist yet.
	Output bool

	span span
	// uri reports whether Value is a percent-encoded URI reference, as glTF writes its buffers' and images' uri, so a rewrite encodes the new path the same way.
	uri bool
	// implied reports a page an SDF font reads without naming it (impliedFontPage), which is not written in the file and so cannot be rewritten.
	implied bool
}

// File is one file Scan read references or a uid from.
type File struct {
	// Path is the file's slash-separated path.
	Path string
	// Kind is what the file was read as.
	Kind FileKind
	// UID is the stable ID in the header of a scene or resource file, or "".
	UID string
	// Root is the project root the file's root-relative paths start from, "." for the scanned directory itself.
	Root string
	// SceneShaped reports, for a KindPrefab file, that it is shaped like a scene document (sceneShaped), so Scan recorded its references as a scene's and game check checks it as a scene.
	SceneShaped bool

	data   []byte
	starts []int
	// uid is the node of the uid value, also when it is empty or null, and uidKey its key; doc is the root mapping of a YAML file.
	uid, uidKey, doc *yaml.Node
}

// Problem is one thing wrong that Scan found or Project.Check reports.
type Problem struct {
	// File is the slash-separated path of the file at fault.
	File string
	// Line is the 1-based line that holds the problem, or 0 when it is about the whole file.
	Line int
	// Message says what is wrong.
	Message string
}

// String formats p as "file:line: message", or "file: message" without a line.
func (p Problem) String() string {
	if p.Line > 0 {
		return p.File + ":" + strconv.Itoa(p.Line) + ": " + p.Message
	}
	return p.File + ": " + p.Message
}

// Project is what Scan found in a directory.
type Project struct {
	// Files are the files read, in path order.
	Files []*File
	// Refs are the references found, in file order and then in the order each file writes them.
	Refs []Ref
	// TextKeys are the localization text key references and definitions found in *.screen.yaml files, YAML string tables, and (when ScanOptions.DataTables is supplied) registered data table `textkey` columns, in file order and then document order.
	TextKeys []TextKeyRef
	// Tags are the gameplay tag definitions and references found across tag registries and gameplay YAML files, in file order and then document order.
	Tags []TagRef
	// ParameterBinds are the reusable scene parameter object bindings found in scene files, in file order and then document order.
	ParameterBinds []ParameterBindRef
	// CutsceneObjects are the scene object IDs timeline cutscenes name, in file order and then document order.
	CutsceneObjects []CutsceneObjectRef
	// Problems are what makes the references unsafe to follow or rewrite: a game.yaml or an index that does not parse, and a uid two files of one project share. A reference to a file that is gone is not one of them; Check reports those.
	Problems []Problem

	fsys       fs.FS
	dataTables *datatable.Registry
	components *sceneformat.ComponentRegistry
	// paths are every file in the scanned directory, in path order, and exists marks them.
	paths  []string
	exists map[string]bool
	// dirs marks the directories in the scanned directory.
	dirs  map[string]bool
	files map[string]*File
	// roots caches the project root of each directory.
	roots map[string]string
	// indexes holds the parsed index of each project root that has a valid one.
	indexes map[string]*Index
	// indexFileRoots marks every project root that had a game.index.yaml on disk (even if unparsable).
	indexFileRoots map[string]bool
	// uids lists the files holding each uid, in path order.
	uids map[string][]string
	// indexProblems are the Problems about game.yaml, which game index cannot fix.
	indexProblems []Problem
	// indexFileProblems are the Problems about game.index.yaml files, which PlanIndex ignores when IndexOptions.Rebuild is set.
	indexFileProblems []Problem
	// unread are YAML files that should have been read for references but do not parse.
	unread []string
	// hashes caches the SHA-256 of files read for Moved.
	hashes map[string]string
	// pending are the YAML files Scan did not read as any kind of file, and pendingUIDs the files among them holding each uid, read when Moved first needs them.
	pending     []string
	pendingUIDs map[string][]string
	// packs records installed library packs declared in scanned game.yaml files so PlanMove can refuse moving individual tracked files out of a pack folder.
	packs []scannedPack
	// modEntries marks files named as a mod's entry script in a mod.yaml manifest, which are never classified as assets.
	modEntries map[string]bool
	// xmlTSX marks .tsx files that parsed as Tiled XML (<tileset>).
	xmlTSX map[string]bool
	// mapTSX marks .tsx files referenced as external tilesets from a Tiled map (.tmj or .tmx) or scene tilesetFile.
	mapTSX map[string]bool
	// tagFileData caches the raw bytes of YAML files holding scanned TagRefs for in-place rewriting.
	tagFileData map[string][]byte
}

// modManifestFileName is the filename of a script mod manifest (modding.ManifestFile).
const modManifestFileName = "mod.yaml"

// scannedPack holds the scanned paths of one installed pack from a game.yaml file.
type scannedPack struct {
	file  string
	name  string
	dir   string
	files []string
}

// ScanOptions configures ScanWith, PlanMoveWith and PlanRenameTextKeyWith.
type ScanOptions struct {
	// DataTables binds YAML file patterns to Go row types so columns tagged `,textkey`
	// are included in Project.TextKeys and rewritten by PlanRenameTextKeyWith.
	DataTables *datatable.Registry
	// Components declares registered scene component types so FieldScene and FieldResource
	// component fields are scanned and rewritten according to their declared kinds.
	Components *sceneformat.ComponentRegistry
}

// Scan walks fsys, such as os.DirFS of a game's directory, and reads every file the package comment lists for its references, uids and project indexes. Directories whose names start with "." or "_", and those named testdata, are skipped, as the go command skips them. A file that does not parse is skipped; game check reports it. Scan returns an error only when fsys's root cannot be read.
func Scan(fsys fs.FS) (*Project, error) {
	return ScanWith(fsys, ScanOptions{})
}

// ScanWith walks fsys like Scan, and additionally uses opts.DataTables (when non-nil) to collect localization text keys from columns tagged `,textkey` in matched YAML data tables.
func ScanWith(fsys fs.FS, opts ScanOptions) (*Project, error) {
	p := &Project{
		fsys:           fsys,
		dataTables:     opts.DataTables,
		components:     opts.Components,
		exists:         make(map[string]bool),
		dirs:           make(map[string]bool),
		files:          make(map[string]*File),
		roots:          make(map[string]string),
		indexes:        make(map[string]*Index),
		indexFileRoots: make(map[string]bool),
		uids:           make(map[string][]string),
		hashes:         make(map[string]string),
		modEntries:     make(map[string]bool),
		xmlTSX:         make(map[string]bool),
		mapTSX:         make(map[string]bool),
	}
	var yamls, jsons, others, indexes, tmxs, tsxs, goFiles []string
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			if name == "." {
				return err
			}
			return nil
		}
		if d.IsDir() {
			if name != "." && skipDir(d.Name()) {
				return fs.SkipDir
			}
			p.dirs[name] = true
			return nil
		}
		p.paths = append(p.paths, name)
		p.exists[name] = true
		lower := strings.ToLower(d.Name())
		switch {
		case d.Name() == IndexFileName:
			indexes = append(indexes, name)
		case strings.HasSuffix(lower, ".yaml"), strings.HasSuffix(lower, ".yml"):
			yamls = append(yamls, name)
		case strings.HasSuffix(lower, ".tmj"), strings.HasSuffix(lower, ".tsj"), strings.HasSuffix(lower, ".ldtk"), strings.HasSuffix(lower, ".gltf"):
			jsons = append(jsons, name)
		case strings.HasSuffix(lower, ".json"):
			others = append(others, name)
		case strings.HasSuffix(lower, ".tmx"):
			tmxs = append(tmxs, name)
		case strings.HasSuffix(lower, ".tsx"):
			tsxs = append(tsxs, name)
		case strings.HasSuffix(lower, ".go") && !strings.HasSuffix(lower, "_test.go"):
			goFiles = append(goFiles, name)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("refs: %w", err)
	}
	for _, name := range indexes {
		p.readIndex(name)
	}
	var pending []string
	for _, name := range yamls {
		if !p.readYAML(name, false) {
			pending = append(pending, name)
		}
	}
	for _, name := range jsons {
		p.readJSON(name, strings.ToLower(path.Ext(name)))
	}
	// A .json file a Tiled map names as an external tileset is a Tiled tileset, as older Tiled versions named them; any other with top-level frames and meta objects is a sprite atlas.
	tilesets := make(map[string]bool)
	for _, r := range p.Refs {
		if r.Field == FieldExternalTileset && strings.EqualFold(path.Ext(r.Target), ".json") {
			tilesets[r.Target] = true
		}
	}
	for _, name := range others {
		switch {
		case tilesets[name]:
			p.readJSON(name, ".tsj")
		case isAtlas(p.fsys, name):
			p.readJSON(name, formatAtlas)
		}
	}
	// A YAML file another file names as a scene or grid map is read as such, whatever its name; reading it may name more.
	for changed := true; changed; {
		changed = false
		for _, r := range p.Refs {
			if (r.Field == FieldScene || r.Field == FieldComponentScene || r.Field == FieldInherits || r.Field == FieldDataLayer || r.Field == FieldAutoloadScene || r.Field == FieldSceneTile) && slices.Contains(pending, r.Target) {
				pending = slices.DeleteFunc(pending, func(s string) bool { return s == r.Target })
				p.readYAML(r.Target, true)
				changed = true
				break
			}
			if r.Field == FieldGridMap && slices.Contains(pending, r.Target) {
				pending = slices.DeleteFunc(pending, func(s string) bool { return s == r.Target })
				p.readGridMapYAML(r.Target)
				changed = true
				break
			}
			if r.Field == FieldTerrain && slices.Contains(pending, r.Target) {
				pending = slices.DeleteFunc(pending, func(s string) bool { return s == r.Target })
				p.readTerrainYAML(r.Target)
				changed = true
				break
			}
			if r.Field == FieldScreen && slices.Contains(pending, r.Target) {
				pending = slices.DeleteFunc(pending, func(s string) bool { return s == r.Target })
				p.readScreenYAML(r.Target)
				changed = true
				break
			}
			if r.Field == FieldLightmaps && slices.Contains(pending, r.Target) {
				pending = slices.DeleteFunc(pending, func(s string) bool { return s == r.Target })
				p.readLightmapsYAML(r.Target)
				changed = true
				break
			}
			if r.Field == project.FieldL10nAssetManifest && slices.Contains(pending, r.Target) {
				pending = slices.DeleteFunc(pending, func(s string) bool { return s == r.Target })
				p.readAssetManifestYAML(r.Target)
				changed = true
				break
			}
		}
	}
	// A .fnt or .json file a label3d names is an SDF font, whose pages are references.
	p.readSDFFonts()
	// Classify .tsx files before scanning data tables so Project.IsAsset distinguishes Tiled XML tilesets from TSX mod scripts.
	for _, name := range tmxs {
		p.readTMXTilesets(name)
	}
	for _, name := range tsxs {
		if data, err := fs.ReadFile(p.fsys, name); err == nil && isTiledTSX(data) {
			p.xmlTSX[name] = true
		}
	}
	for _, r := range p.Refs {
		if (r.Field == FieldExternalTileset || r.Field == FieldTilesetFile) && r.Target != "" && strings.EqualFold(path.Ext(r.Target), ".tsx") {
			p.mapTSX[r.Target] = true
		}
	}
	var stillPending []string
	for _, name := range pending {
		if !p.readDataTableYAML(name) {
			stillPending = append(stillPending, name)
		}
	}
	p.pending = stillPending
	p.scanTags(yamls)
	p.scanSceneParameterValues()
	p.readGoEmbeds(goFiles)
	slices.SortFunc(p.Files, func(a, b *File) int { return cmp.Compare(a.Path, b.Path) })
	slices.SortStableFunc(p.Refs, func(a, b Ref) int { return cmp.Compare(a.File, b.File) })
	slices.SortStableFunc(p.TextKeys, func(a, b TextKeyRef) int { return cmp.Compare(a.File, b.File) })
	slices.SortStableFunc(p.Tags, func(a, b TagRef) int { return cmp.Compare(a.File, b.File) })
	slices.SortStableFunc(p.ParameterBinds, func(a, b ParameterBindRef) int { return cmp.Compare(a.File, b.File) })
	slices.SortStableFunc(p.CutsceneObjects, func(a, b CutsceneObjectRef) int { return cmp.Compare(a.File, b.File) })
	for _, f := range p.Files {
		if f.UID == "" {
			continue
		}
		holders := p.holders(f.UID, f.Root)
		if len(holders) > 1 && holders[0] != f.Path {
			p.problem(f.Path, f.uid.Line, "uid %q is also the uid of %s: one of them is a copy, which game index gives a new uid", f.UID, holders[0])
		}
	}
	return p, nil
}

// holders returns the files of the project at root that hold the uid id, in path order. Files of different projects may share a uid, as two games made from one template do, since each project's index is its own.
func (p *Project) holders(id, root string) []string {
	var out []string
	for _, h := range p.uids[id] {
		if p.files[h].Root == root {
			out = append(out, h)
		}
	}
	return out
}

// skipDir reports whether the walk skips a directory called name, as the go command skips it.
func skipDir(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata"
}

func (p *Project) problem(file string, line int, format string, args ...any) {
	p.Problems = append(p.Problems, Problem{File: file, Line: line, Message: fmt.Sprintf(format, args...)})
}

// Exists reports whether the scanned directory held a file at name when Scan walked it.
func (p *Project) Exists(name string) bool { return p.exists[name] }

// Root returns the project root of the file at name: the nearest directory above it that holds game.yaml, nsgo.yaml or go.mod, or "." when none does.
func (p *Project) Root(name string) string { return p.rootOf(path.Dir(name)) }

func (p *Project) rootOf(dir string) string {
	if r, ok := p.roots[dir]; ok {
		return r
	}
	root := "."
	if dir != "." {
		if p.exists[path.Join(dir, project.FileName)] || p.exists[path.Join(dir, project.NSGoFileName)] || p.exists[path.Join(dir, "go.mod")] {
			root = dir
		} else {
			root = p.rootOf(path.Dir(dir))
		}
	}
	p.roots[dir] = root
	return root
}

// Index returns the parsed index at the project root root, or nil when it has none or it does not parse.
func (p *Project) Index(root string) *Index { return p.indexes[root] }

func (p *Project) readIndex(name string) {
	p.indexFileRoots[path.Dir(name)] = true
	data, err := fs.ReadFile(p.fsys, name)
	if err != nil {
		p.problem(name, 0, "%v", unwrapPathError(err))
		p.indexFileProblems = append(p.indexFileProblems, p.Problems[len(p.Problems)-1])
		return
	}
	ix, err := ParseIndex(data)
	if err != nil {
		if te, ok := errors.AsType[*yaml.TypeError](err); ok {
			for _, m := range te.Errors {
				line, msg := splitYAMLLine(m)
				p.problem(name, line, "%s", msg)
				p.indexFileProblems = append(p.indexFileProblems, p.Problems[len(p.Problems)-1])
			}
			return
		}
		line, msg := problemFromError(err)
		p.problem(name, line, "%s", msg)
		p.indexFileProblems = append(p.indexFileProblems, p.Problems[len(p.Problems)-1])
		return
	}
	p.indexes[path.Dir(name)] = ix
}

// problemFromError extracts a 1-based line number and message from a *loaderr.Error when available, falling back to splitYAMLLine.
func problemFromError(err error) (int, string) {
	if le, ok := loaderr.As(err); ok {
		msg := le.Problem
		if le.Fix != "" {
			msg += "; fix: " + le.Fix
		}
		return le.Line, msg
	}
	return splitYAMLLine(err.Error())
}

// splitYAMLLine takes the first "line N: " out of a yaml message and returns N and the rest, or 0 and msg when it names no line.
func splitYAMLLine(msg string) (int, string) {
	const prefix = "line "
	for off := 0; ; {
		idx := strings.Index(msg[off:], prefix)
		if idx < 0 {
			return 0, msg
		}
		start := off + idx
		digStart := start + len(prefix)
		p := digStart
		for p < len(msg) && msg[p] >= '0' && msg[p] <= '9' {
			p++
		}
		if p > digStart && p+1 < len(msg) && msg[p] == ':' && msg[p+1] == ' ' {
			n, err := strconv.Atoi(msg[digStart:p])
			if err != nil {
				return 0, msg
			}
			return n, msg[:start] + msg[p+2:]
		}
		off = digStart
	}
}

func unwrapPathError(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}

// readYAML reads the YAML file at name as game.yaml, a resource file, or a scene when its name says so or asScene is set. It reports whether the file was read as one of them; a file that is none of them, or does not parse, is left for a later reference to name as a scene.
func (p *Project) readYAML(name string, asScene bool) bool {
	data, err := fs.ReadFile(p.fsys, name)
	if err != nil {
		return false
	}
	if path.Base(name) == project.FileName {
		p.readProject(name, data)
		return true
	}
	if path.Base(name) == modManifestFileName {
		p.readModManifest(name, data)
		return true
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		if asScene || isSceneName(name) || isPrefabName(name) || isCutsceneName(name) || isScreenName(name) || isGridMapName(name) || isTilesetName(name) || isLightmapsName(name) {
			p.unread = append(p.unread, name)
		}
		return false
	}
	doc := root.Content[0]
	f := &File{Path: name, data: data, starts: lineStarts(data), doc: doc, Root: p.Root(name)}
	switch {
	case isResourceKind(field(doc, "type")):
		f.Kind = KindResource
		p.add(f)
		switch resource.Kind(field(doc, "type").Value) {
		case resource.KindMaterial:
			p.ref(f, field(doc, "shaderGraph"), FieldShaderGraph)
			p.ref(f, field(doc, "texture"), FieldTexture)
			if nm := field(doc, "normalMap"); nm != nil {
				p.ref(f, field(nm, "texture"), FieldTexture)
			}
			p.ref(f, field(doc, "ormMap"), FieldTexture)
			p.ref(f, field(doc, "metallicMap"), FieldTexture)
			p.ref(f, field(doc, "roughnessMap"), FieldTexture)
			if em := field(doc, "emissiveMap"); em != nil {
				p.ref(f, field(em, "texture"), FieldTexture)
			}
			if hm := field(doc, "heightMap"); hm != nil {
				p.ref(f, field(hm, "texture"), FieldTexture)
			}
			if tm := field(doc, "tintMask"); tm != nil {
				p.ref(f, field(tm, "texture"), FieldTexture)
			}
			if d := field(doc, "displacement"); d != nil {
				p.ref(f, field(d, "texture"), FieldTexture)
			}
			if wm := field(field(doc, "outline"), "widthMap"); wm != nil {
				p.ref(f, field(wm, "texture"), FieldTexture)
			}
			if face := field(field(doc, "toon"), "faceShadow"); face != nil {
				p.ref(f, field(face, "texture"), FieldTexture)
			}
		case resource.KindMusic:
			for _, clip := range items(field(doc, "clips")) {
				p.ref(f, field(clip, "source"), FieldMusicSource)
				for _, stem := range items(field(clip, "stems")) {
					p.ref(f, stem, FieldMusicStem)
				}
			}
		case resource.KindSoundBlend:
			for _, set := range items(field(doc, "sets")) {
				for _, layer := range items(field(set, "layers")) {
					p.ref(f, field(layer, "source"), FieldSoundBlendSource)
				}
			}
		case resource.KindTheme:
			for _, kv := range pairs(field(doc, "styleBoxes")) {
				p.ref(f, field(kv[1], "image"), FieldThemeImage)
			}
		case resource.KindAnimation:
			for _, sk := range items(field(doc, "sounds")) {
				p.ref(f, field(sk, "sound"), FieldSound)
			}
			for _, ck := range items(field(doc, "clips")) {
				p.ref(f, field(ck, "clip"), FieldClip)
			}
		}
		return true
	case isCutsceneName(name):
		f.Kind = KindCutscene
		p.add(f)
		p.cutsceneRefs(f, doc)
		return true
	case isScreenName(name):
		f.Kind = KindScreen
		p.add(f)
		p.ref(f, field(doc, "theme"), FieldScreenTheme)
		for _, kv := range pairs(field(doc, "animations")) {
			p.ref(f, kv[1], FieldScreenAnimation)
		}
		p.screenRefs(f, field(doc, "nodes"), 0)
		return true
	case isStatesName(name):
		f.Kind = KindStates
		p.add(f)
		for _, st := range items(field(doc, "states")) {
			p.ref(f, field(st, "clip"), FieldClip)
		}
		return true
	case isPrefabName(name):
		f.Kind = KindPrefab
		p.add(f)
		// A prefab file shaped like a scene loads as one when an object instances it with scene:, so its scene-level fields are references too.
		if f.SceneShaped = sceneShaped(doc); f.SceneShaped {
			p.sceneRefs(f, doc)
		} else {
			p.prefabRefs(f, doc)
		}
		return true
	case asScene || isSceneName(name):
		f.Kind = KindScene
		p.add(f)
		p.sceneRefs(f, doc)
		return true
	case isTilesetName(name):
		f.Kind = KindTileset
		p.add(f)
		p.ref(f, field(doc, "image"), FieldTilesetImage)
		for _, st := range items(field(doc, "scenes")) {
			p.ref(f, field(st, "scene"), FieldSceneTile)
		}
		return true
	case isStringTableDoc(doc):
		f.Kind = KindStringTable
		p.add(f)
		p.stringTableKeys(f, doc)
		return true
	case isAssetManifestDoc(doc):
		f.Kind = KindAssetManifest
		p.add(f)
		p.assetManifestRefs(f, doc)
		return true
	case isGridMapName(name):
		f.Kind = KindGridMap
		p.add(f)
		p.ref(f, field(doc, "meshLibrary"), FieldMeshLibrary)
		return true
	case isTerrainName(name):
		f.Kind = KindTerrain
		p.add(f)
		p.terrainRefs(f, doc)
		return true
	case isLightmapsName(name):
		f.Kind = KindLightmaps
		p.add(f)
		p.lightmapsRefs(f, doc)
		return true
	case isVoxelName(name):
		f.Kind = KindVoxel
		p.add(f)
		for _, m := range items(field(doc, "materials")) {
			p.fileRef(f, field(m, "path"), FieldVoxelMaterial)
		}
		return true
	}
	return false
}

// readLightmapsYAML reads the YAML file at name as a baked lightmap sidecar referenced by a scene.
func (p *Project) readLightmapsYAML(name string) {
	data, err := fs.ReadFile(p.fsys, name)
	if err != nil {
		return
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		p.unread = append(p.unread, name)
		return
	}
	doc := root.Content[0]
	f := &File{Path: name, Kind: KindLightmaps, data: data, starts: lineStarts(data), doc: doc, Root: p.Root(name)}
	p.add(f)
	p.lightmapsRefs(f, doc)
}

func (p *Project) lightmapsRefs(f *File, doc *yaml.Node) {
	p.ref(f, field(doc, "probeGrid"), FieldLightProbeGrid)
	for _, a := range items(field(doc, "atlases")) {
		p.ref(f, field(a, "path"), FieldLightmapAtlas)
		p.ref(f, field(a, "directionalPath"), FieldLightmapDirectional)
	}
	for _, o := range items(field(doc, "objects")) {
		if uv2 := field(o, "uv2"); uv2 != nil {
			p.ref(f, field(uv2, "buffer"), FieldLightmapUV2Buffer)
		}
	}
}

// readScreenYAML reads the YAML file at name as a gameui screen document referenced by another screen's screen field.
func (p *Project) readScreenYAML(name string) {
	data, err := fs.ReadFile(p.fsys, name)
	if err != nil {
		return
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		p.unread = append(p.unread, name)
		return
	}
	doc := root.Content[0]
	f := &File{Path: name, Kind: KindScreen, data: data, starts: lineStarts(data), doc: doc, Root: p.Root(name)}
	p.add(f)
	p.ref(f, field(doc, "theme"), FieldScreenTheme)
	for _, kv := range pairs(field(doc, "animations")) {
		p.ref(f, kv[1], FieldScreenAnimation)
	}
	p.screenRefs(f, field(doc, "nodes"), 0)
}

// readGridMapYAML reads the YAML file at name as a world3d GridMap document referenced by a scene.
func (p *Project) readGridMapYAML(name string) {
	data, err := fs.ReadFile(p.fsys, name)
	if err != nil {
		return
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		p.unread = append(p.unread, name)
		return
	}
	doc := root.Content[0]
	f := &File{Path: name, Kind: KindGridMap, data: data, starts: lineStarts(data), doc: doc, Root: p.Root(name)}
	p.add(f)
	p.ref(f, field(doc, "meshLibrary"), FieldMeshLibrary)
}

// readAssetManifestYAML reads the YAML file at name as a localized asset manifest referenced by game.yaml's l10n.assetManifests.
func (p *Project) readAssetManifestYAML(name string) {
	data, err := fs.ReadFile(p.fsys, name)
	if err != nil {
		return
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		p.unread = append(p.unread, name)
		return
	}
	doc := root.Content[0]
	f := &File{Path: name, Kind: KindAssetManifest, data: data, starts: lineStarts(data), doc: doc, Root: p.Root(name)}
	p.add(f)
	p.assetManifestRefs(f, doc)
}

// readTerrainYAML reads the YAML file at name as a world3d Terrain document referenced by a scene.
func (p *Project) readTerrainYAML(name string) {
	data, err := fs.ReadFile(p.fsys, name)
	if err != nil {
		return
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		p.unread = append(p.unread, name)
		return
	}
	doc := root.Content[0]
	f := &File{Path: name, Kind: KindTerrain, data: data, starts: lineStarts(data), doc: doc, Root: p.Root(name)}
	p.add(f)
	p.terrainRefs(f, doc)
}

// readProject reads the paths of the game.yaml at name through package project, which owns its schema. A game.yaml that project.Parse refuses is a problem, and its paths are neither checked nor rewritten until it is fixed.
func (p *Project) readProject(name string, data []byte) {
	f := &File{Path: name, Kind: KindProject, data: data, starts: lineStarts(data), Root: p.Root(name)}
	p.add(f)
	paths, err := project.PathRefs(data)
	if err != nil {
		line, msg := problemFromError(err)
		p.problem(name, line, "%s", msg)
		p.indexProblems = append(p.indexProblems, p.Problems[len(p.Problems)-1])
		return
	}
	hasPack := false
	for _, pr := range paths {
		if pr.Field == project.FieldPackDir {
			hasPack = true
		}
		if r := p.ref(f, pr.Node, pr.Field); r != nil {
			r.Dir, r.Output = pr.Dir, pr.Output
		}
	}
	if hasPack {
		if proj, err := project.Parse(data); err == nil {
			for _, pk := range proj.Packs {
				dir := path.Join(f.Root, pk.Dir)
				files := make([]string, len(pk.Files))
				for i, rel := range pk.Files {
					files[i] = path.Join(dir, rel)
				}
				p.packs = append(p.packs, scannedPack{file: name, name: pk.Name, dir: dir, files: files})
			}
		}
	}
}

// isSceneName reports whether name is a scene or sub-level file by its name, *.scene.yaml, *.scene.yml, *.layer.yaml or *.layer.yml.
func isSceneName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".scene.yaml") || strings.HasSuffix(lower, ".scene.yml") ||
		strings.HasSuffix(lower, ".layer.yaml") || strings.HasSuffix(lower, ".layer.yml")
}

// isPrefabName reports whether name is a prefab file by its name, *.prefab.yaml or *.prefab.yml.
func isPrefabName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".prefab.yaml") || strings.HasSuffix(lower, ".prefab.yml")
}

// isPrefabFileRef reports whether n holds a path-valued prefab reference (such as "prefabs/slime.prefab.yaml") rather than a bare prefab name looked up in an AssetResolver.
func (p *Project) isPrefabFileRef(root string, n *yaml.Node) bool {
	if n == nil || n.Kind != yaml.ScalarNode || n.Value == "" || (n.Tag != "" && n.Tag != "!!str") {
		return false
	}
	if !validPath(n.Value) {
		return false
	}
	lower := strings.ToLower(n.Value)
	if strings.ContainsRune(n.Value, '/') || strings.HasSuffix(lower, ".yaml") || strings.HasSuffix(lower, ".yml") {
		return true
	}
	return p.exists[path.Join(root, n.Value)]
}

// sceneOnlyFields are the top-level fields of a sceneformat.SceneDoc that a scene object (sceneformat.ObjectDoc) does not have.
var sceneOnlyFields = []string{"navMesh", "lightmaps", "virtualWidth", "virtualHeight", "backgroundColor", "ambientColor", "soundZoneDefaultBus", "environment", "tilemaps", "layerOverrides", "parameterValues", "partition", "connections"}

// sceneShaped reports whether the prefab document doc is shaped like a scene: its layers are a sequence (an object's layers is a bit mask), or it sets a field only a scene has.
func sceneShaped(doc *yaml.Node) bool {
	if l := field(doc, "layers"); l != nil && l.Kind == yaml.SequenceNode {
		return true
	}
	for _, k := range sceneOnlyFields {
		if field(doc, k) != nil {
			return true
		}
	}
	return false
}

// prefabRefs records the references of a *.prefab.yaml document: the prefab it inherits, any scene/prefab/material/model/gridMap/particle/animator/skeletal references, and nested layers if the prefab is scene-shaped.
func (p *Project) prefabRefs(f *File, doc *yaml.Node) {
	p.ref(f, field(doc, "inherits"), FieldInherits)
	for _, dl := range items(field(doc, "dataLayers")) {
		p.ref(f, field(dl, "file"), FieldDataLayer)
	}
	p.ref(f, field(doc, "scene"), FieldScene)
	if pf := field(doc, "prefab"); p.isPrefabFileRef(f.Root, pf) {
		p.ref(f, pf, FieldPrefab)
	}
	p.ref(f, field(doc, "material"), FieldMaterial)
	p.ref(f, field(doc, "model"), FieldModel)
	p.ref(f, field(doc, "gridMap"), FieldGridMap)
	p.ref(f, field(doc, "terrain"), FieldTerrain)
	p.animatorRefs(f, field(doc, "components"))
	p.ref(f, field(field(doc, "particles"), "file"), FieldParticles)
	p.ref(f, field(field(doc, "particles"), "effect"), FieldParticles)
	p.ref(f, field(field(doc, "particles3d"), "file"), FieldParticles3D)
	p.ref(f, field(field(doc, "particles3d"), "effect"), FieldParticles3D)
	p.ref(f, field(field(doc, "csg"), "font"), FieldCSGFont)
	p.ref(f, field(field(doc, "occluder"), "model"), FieldOccluderModel)
	p.ref(f, field(field(doc, "label3d"), "font"), FieldLabel3DFont)
	p.ref(f, field(field(doc, "sprite3d"), "texture"), FieldSprite3DTexture)
	p.ref(f, field(field(doc, "light"), "projector"), FieldLightProjector)
	p.fogVolumeRefs(f, doc)
	p.skeletalComponentRef(f, doc)
	p.soundEmitterRefs(f, doc)
	p.componentFieldRefs(f, field(doc, "components"))
	for _, l := range items(field(doc, "layers")) {
		p.tilemapRefs(f, field(l, "tilemap"))
		p.objectRefs(f, field(l, "objects"), 0)
	}
}

// readDataTableYAML inspects a pending YAML file as a data table (either a canonical version/rows document or a mapping holding sequences of row mappings) and records any project file path references found in row cells as well as `textkey` column occurrences when ScanOptions.DataTables matches name. It returns true when the file is recorded as KindDataTable.
func (p *Project) readDataTableYAML(name string) bool {
	data, err := fs.ReadFile(p.fsys, name)
	if err != nil {
		return false
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return false
	}
	doc := root.Content[0]
	f := &File{Path: name, Kind: KindDataTable, data: data, starts: lineStarts(data), doc: doc, Root: p.Root(name)}
	nested := isCanonicalDataTableDoc(doc)
	aliasBudget := maxDataTableRefAliasNodes
	var found []Ref
	for _, kv := range pairs(doc) {
		seq := kv[1]
		if seq == nil || seq.Kind != yaml.SequenceNode {
			continue
		}
		for _, rawRow := range seq.Content {
			rowInAlias := rawRow != nil && rawRow.Kind == yaml.AliasNode
			row := deref(rawRow)
			if row == nil || row.Kind != yaml.MappingNode {
				continue
			}
			for i := 0; i+1 < len(row.Content); i += 2 {
				rawV := row.Content[i+1]
				valInAlias := rowInAlias || (rawV != nil && rawV.Kind == yaml.AliasNode)
				p.collectDataTableCellRefs(f, rawV, nested, 0, &aliasBudget, valInAlias, &found)
			}
		}
	}
	var foundTextKeys []TextKeyRef
	if rt := p.matchDataTableRowType(f); rt != nil {
		textKeyBudget := maxDataTableRefAliasNodes
		p.collectDataTableTextKeys(f, doc, rt, &textKeyBudget, &foundTextKeys)
	}
	if len(found) == 0 && len(foundTextKeys) == 0 {
		return false
	}
	p.add(f)
	p.Refs = append(p.Refs, found...)
	p.TextKeys = append(p.TextKeys, foundTextKeys...)
	return true
}

func (p *Project) matchDataTableRowType(f *File) *datatable.RowType {
	if p.dataTables == nil {
		return nil
	}
	if rt := p.dataTables.Match(f.Path); rt != nil {
		return rt
	}
	if f.Root != "." {
		rel := strings.TrimPrefix(f.Path, rootPrefix(f.Root))
		if rel != f.Path {
			return p.dataTables.Match(rel)
		}
	}
	return nil
}

const (
	maxDataTableRefDepth      = 32
	maxDataTableRefAliasNodes = 65536
)

func (p *Project) collectDataTableTextKeys(f *File, doc *yaml.Node, rt *datatable.RowType, aliasBudget *int, out *[]TextKeyRef) {
	ver := field(doc, "version")
	if ver == nil || ver.Kind != yaml.ScalarNode || ver.Value != strconv.Itoa(datatable.FormatVersion) {
		return
	}
	rows := field(doc, "rows")
	if rows == nil || rows.Kind != yaml.SequenceNode {
		return
	}
	for _, rawRow := range rows.Content {
		inAlias := rawRow != nil && rawRow.Kind == yaml.AliasNode
		p.collectDataTableStructTextKeys(f, rawRow, rt, 0, aliasBudget, inAlias, out)
	}
}

func (p *Project) collectDataTableStructTextKeys(f *File, node *yaml.Node, rt *datatable.RowType, depth int, aliasBudget *int, inAlias bool, out *[]TextKeyRef) {
	if depth > maxDataTableRefDepth || rt == nil {
		return
	}
	if node != nil && node.Kind == yaml.AliasNode {
		inAlias = true
	}
	node = deref(node)
	if node == nil || node.Kind != yaml.MappingNode {
		return
	}
	if inAlias && aliasBudget != nil {
		if *aliasBudget <= 0 {
			return
		}
		*aliasBudget--
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		kNode, rawV := node.Content[i], node.Content[i+1]
		spec, ok := rt.Column(kNode.Value)
		if !ok {
			continue
		}
		valInAlias := inAlias || (rawV != nil && rawV.Kind == yaml.AliasNode)
		val := deref(rawV)
		if val == nil || val.Tag == "!!null" {
			continue
		}
		if spec.TextKey {
			if spec.Kind == datatable.KindList {
				if val.Kind != yaml.SequenceNode {
					continue
				}
				for _, elem := range val.Content {
					if r, ok := buildTextKeyRef(f, elem, FieldDataTableTextKey, ""); ok {
						*out = append(*out, r)
					}
				}
				continue
			}
			if r, ok := buildTextKeyRef(f, val, FieldDataTableTextKey, ""); ok {
				*out = append(*out, r)
			}
			continue
		}
		if spec.Kind == datatable.KindMap || spec.Kind == datatable.KindList {
			p.collectDataTableNestedTextKeys(f, val, spec.Type, depth+1, aliasBudget, valInAlias, out)
		}
	}
}

func (p *Project) collectDataTableNestedTextKeys(f *File, n *yaml.Node, t reflect.Type, depth int, aliasBudget *int, inAlias bool, out *[]TextKeyRef) {
	if depth > maxDataTableRefDepth || t == nil {
		return
	}
	if n != nil && n.Kind == yaml.AliasNode {
		inAlias = true
	}
	n = deref(n)
	if n == nil || n.Tag == "!!null" {
		return
	}
	if inAlias && aliasBudget != nil {
		if *aliasBudget <= 0 {
			return
		}
		*aliasBudget--
	}
	for steps := 0; t.Kind() == reflect.Pointer; steps++ {
		if steps > maxDataTableRefDepth {
			return
		}
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Slice:
		if n.Kind != yaml.SequenceNode {
			return
		}
		for _, elem := range n.Content {
			elemInAlias := inAlias || (elem != nil && elem.Kind == yaml.AliasNode)
			p.collectDataTableNestedTextKeys(f, elem, t.Elem(), depth+1, aliasBudget, elemInAlias, out)
		}
	case reflect.Map:
		if n.Kind != yaml.MappingNode {
			return
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			rawV := n.Content[i+1]
			valInAlias := inAlias || (rawV != nil && rawV.Kind == yaml.AliasNode)
			p.collectDataTableNestedTextKeys(f, rawV, t.Elem(), depth+1, aliasBudget, valInAlias, out)
		}
	case reflect.Struct:
		if n.Kind != yaml.MappingNode {
			return
		}
		subRT, err := datatable.RowTypeOf(t)
		if err != nil {
			return
		}
		p.collectDataTableStructTextKeys(f, n, subRT, depth+1, aliasBudget, inAlias, out)
	}
}

// readModManifest records the entry script named by a mod.yaml manifest so Project.IsAsset never classifies it as a tileset asset.
func (p *Project) readModManifest(name string, data []byte) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 || root.Content[0].Kind != yaml.MappingNode {
		return
	}
	entry := field(root.Content[0], "entry")
	if entry == nil || entry.Kind != yaml.ScalarNode || entry.Value == "" || (entry.Tag != "" && entry.Tag != "!!str") {
		return
	}
	entryVal := strings.TrimPrefix(entry.Value, "./")
	if !validPath(entryVal) || hasVolume(entryVal) || hasScheme(entryVal) {
		return
	}
	p.modEntries[path.Join(path.Dir(name), entryVal)] = true
}

// readTMXTilesets records .tsx external tileset paths referenced by a Tiled XML map (.tmx) so Project.IsAsset classifies them as tilesets.
func (p *Project) readTMXTilesets(name string) {
	data, err := fs.ReadFile(p.fsys, name)
	if err != nil {
		return
	}
	for _, src := range parseTMXTilesetSources(data) {
		if target, ok := resolveFrom(path.Dir(name), src); ok && strings.EqualFold(path.Ext(target), ".tsx") {
			p.mapTSX[target] = true
		}
	}
}

// isCanonicalDataTableDoc reports whether doc has the canonical versioned datatable
// envelope (only version: 1 and rows). Only canonical data tables recurse into nested
// mappings and sequences, so other pending YAML formats (such as unextended scene files
// awaiting UID matching) are never misclassified as data tables.
func isCanonicalDataTableDoc(doc *yaml.Node) bool {
	if doc == nil || doc.Kind != yaml.MappingNode {
		return false
	}
	hasVersion := false
	hasRows := false
	for _, kv := range pairs(doc) {
		switch kv[0].Value {
		case "version":
			if kv[1] == nil || kv[1].Kind != yaml.ScalarNode || kv[1].ShortTag() != "!!int" || kv[1].Value != strconv.Itoa(datatable.FormatVersion) {
				return false
			}
			hasVersion = true
		case "rows":
			if kv[1] == nil || kv[1].Kind != yaml.SequenceNode {
				return false
			}
			hasRows = true
		default:
			return false
		}
	}
	return hasVersion && hasRows
}

func (p *Project) collectDataTableCellRefs(f *File, n *yaml.Node, nested bool, depth int, aliasBudget *int, inAlias bool, out *[]Ref) {
	if depth > maxDataTableRefDepth {
		return
	}
	if n != nil && n.Kind == yaml.AliasNode {
		inAlias = true
	}
	n = deref(n)
	if n == nil {
		return
	}
	if inAlias && aliasBudget != nil {
		if *aliasBudget <= 0 {
			return
		}
		*aliasBudget--
	}
	switch n.Kind {
	case yaml.ScalarNode:
		if n.Value == "" || (n.Tag != "" && n.Tag != "!!str") || !validPath(n.Value) || hasVolume(n.Value) || hasScheme(n.Value) {
			return
		}
		target := path.Join(f.Root, n.Value)
		_, indexed := p.indexes[f.Root].Lookup(strings.TrimPrefix(target, rootPrefix(f.Root)))
		if !p.exists[target] && !indexed && !isKnownProjectYAMLRef(n.Value) && !p.IsAsset(target) {
			return
		}
		r := Ref{File: f.Path, Line: n.Line, Column: n.Column, Field: FieldDataTable, Value: n.Value, Target: target}
		if s, err := yamlSpan(f.data, f.starts, n); err == nil {
			r.span = s
		} else {
			r.span = span{start: -1}
		}
		*out = append(*out, r)
	case yaml.SequenceNode:
		for _, elem := range n.Content {
			if elem == nil {
				continue
			}
			elemInAlias := inAlias || elem.Kind == yaml.AliasNode
			resolved := deref(elem)
			if resolved == nil {
				continue
			}
			if nested || resolved.Kind == yaml.ScalarNode {
				p.collectDataTableCellRefs(f, resolved, nested, depth+1, aliasBudget, elemInAlias, out)
			}
		}
	case yaml.MappingNode:
		if !nested {
			return
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			rawV := n.Content[i+1]
			valInAlias := inAlias || (rawV != nil && rawV.Kind == yaml.AliasNode)
			p.collectDataTableCellRefs(f, rawV, nested, depth+1, aliasBudget, valInAlias, out)
		}
	}
}

func isKnownProjectYAMLRef(v string) bool {
	lower := strings.ToLower(v)
	for _, suf := range []string{
		".prefab.yaml", ".prefab.yml",
		".scene.yaml", ".scene.yml",
		".layer.yaml", ".layer.yml",
		".material.yaml", ".material.yml",
		".curve.yaml", ".curve.yml",
		".gradient.yaml", ".gradient.yml",
		".animation.yaml", ".animation.yml",
		".theme.yaml", ".theme.yml",
		".buslayout.yaml", ".buslayout.yml",
		".physicsmaterial.yaml", ".physicsmaterial.yml",
		".animgraph.yaml", ".animgraph.yml",
		".sound.yaml", ".sound.yml",
		".music.yaml", ".music.yml",
		".labelstyle.yaml", ".labelstyle.yml",
		".tileset.yaml", ".tileset.yml",
		".terrain.yaml", ".terrain.yml",
		".cutscene.yaml", ".cutscene.yml",
		".screen.yaml", ".screen.yml",
		".states.yaml", ".states.yml",
		".gridmap.yaml", ".gridmap.yml",
		".foliage.yaml", ".foliage.yml",
		".particles.yaml", ".particles.yml",
		".particles3d.yaml", ".particles3d.yml",
		".effect.yaml", ".effect.yml",
		".skel.yaml", ".skel.yml",
	} {
		if strings.HasSuffix(lower, suf) {
			return true
		}
	}
	return false
}

// isCutsceneName reports whether name is a cutscene file by its name, *.cutscene.yaml or *.cutscene.yml.
func isCutsceneName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".cutscene.yaml") || strings.HasSuffix(lower, ".cutscene.yml")
}

// cutsceneRefs records the scene, video source, audio, animation, nested cutscene and particle references of a cutscene document, and the scene object IDs its tracks name. URI sources such as asset: or https: name no project-relative file and are skipped.
func (p *Project) cutsceneRefs(f *File, doc *yaml.Node) {
	sceneNode := field(doc, "scene")
	p.ref(f, sceneNode, FieldScene)
	scene := ""
	if sceneNode != nil && sceneNode.Kind == yaml.ScalarNode {
		scene = sceneNode.Value
	}
	object := func(n *yaml.Node, what string) {
		if n == nil || n.Kind != yaml.ScalarNode || n.Value == "" || (n.Tag != "" && n.Tag != "!!str") {
			return
		}
		p.CutsceneObjects = append(p.CutsceneObjects, CutsceneObjectRef{File: f.Path, Line: n.Line, Column: n.Column, Scene: scene, Field: what, Object: n.Value})
	}
	for _, tr := range items(field(doc, "tracks")) {
		object(field(tr, "target"), FieldCutsceneTarget)
		object(field(tr, "upper"), FieldCutsceneIKUpper)
		object(field(tr, "lower"), FieldCutsceneIKLower)
		object(field(tr, "end"), FieldCutsceneIKEnd)
		for _, lim := range items(field(tr, "limits")) {
			object(field(lim, "joint"), FieldCutsceneIKLimit)
		}
		chainField := FieldCutsceneSplineIKChain
		if k := field(tr, "kind"); k != nil && k.Value == "ik" {
			chainField = FieldCutsceneIKChain
		}
		for _, id := range items(field(tr, "chain")) {
			object(id, chainField)
		}
		object(field(tr, "root"), FieldCutsceneSpringRoot)
		object(field(tr, "tip"), FieldCutsceneSpringTip)
		for _, col := range items(field(field(tr, "spring"), "colliders")) {
			object(field(col, "object"), FieldCutsceneSpringCollider)
		}
		object(field(tr, "object"), FieldCutsceneStretchObject)
		for _, cl := range items(field(tr, "clips")) {
			object(field(cl, "target"), FieldCutsceneTarget)
			object(field(cl, "poleTarget"), FieldCutsceneIKPoleTarget)
			object(field(cl, "path"), FieldCutscenePath)
			object(field(cl, "parent"), FieldCutsceneParent)
		}
	}
	if src := field(doc, "source"); src != nil && !hasScheme(src.Value) {
		p.ref(f, src, FieldCutsceneSource)
	}
	for _, tr := range items(field(doc, "tracks")) {
		kind := field(tr, "kind")
		if kind == nil {
			continue
		}
		switch kind.Value {
		case "sound", "music":
			for _, cl := range items(field(tr, "clips")) {
				if src := field(cl, "source"); src != nil && !hasScheme(src.Value) {
					p.ref(f, src, FieldCutsceneAudio)
				}
			}
		case "animation":
			for _, cl := range items(field(tr, "clips")) {
				if anim := field(cl, "animation"); anim != nil {
					p.ref(f, anim, FieldCutsceneAnimation)
				}
				if src := field(cl, "gltfSource"); src != nil {
					p.ref(f, src, FieldCutsceneGLTFSource)
				}
				for _, name := range [...]string{"sourceBoneMap", "boneMap"} {
					if m := field(cl, name); m != nil {
						p.ref(f, m, FieldCutsceneBoneMap)
					}
				}
			}
		case "control":
			for _, cl := range items(field(tr, "clips")) {
				if nested := field(cl, "cutscene"); nested != nil {
					p.ref(f, nested, FieldCutsceneNested)
				}
				if part := field(cl, "particles"); part != nil {
					p.ref(f, part, FieldCutsceneParticles)
				}
				if part3d := field(cl, "particles3d"); part3d != nil {
					p.ref(f, part3d, FieldCutsceneParticles3D)
				}
			}
		}
	}
}

// isScreenName reports whether name is a gameui screen file by its name, *.screen.yaml or *.screen.yml.
func isScreenName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".screen.yaml") || strings.HasSuffix(lower, ".screen.yml")
}

// isStringTableDoc reports whether doc is a versioned YAML localization string table (l10n.StringTable):
// a mapping with scalar version and locale keys and only keys from {version, locale, strings, plurals}.
func isStringTableDoc(doc *yaml.Node) bool {
	if doc == nil || doc.Kind != yaml.MappingNode {
		return false
	}
	hasVersion, hasLocale, hasEntries := false, false, false
	for i := 0; i+1 < len(doc.Content); i += 2 {
		k, v := doc.Content[i].Value, deref(doc.Content[i+1])
		switch k {
		case "version":
			if v == nil || v.Kind != yaml.ScalarNode {
				return false
			}
			hasVersion = true
		case "locale":
			if v == nil || v.Kind != yaml.ScalarNode || v.Value == "" {
				return false
			}
			hasLocale = true
		case "strings", "plurals":
			if v != nil && v.Kind == yaml.MappingNode {
				hasEntries = true
			}
		default:
			return false
		}
	}
	return hasVersion && hasLocale && hasEntries
}

// isAssetManifestDoc reports whether doc is a versioned YAML localized asset manifest (l10n.AssetManifest):
// a mapping with scalar version, only keys from {version, base_locale, assets, groups}, and either a scalar base_locale
// or an assets mapping whose entries map logical names to locale->path mappings.
func isAssetManifestDoc(doc *yaml.Node) bool {
	if doc == nil || doc.Kind != yaml.MappingNode {
		return false
	}
	hasVersion, hasBaseLocale, hasAssets := false, false, false
	for i := 0; i+1 < len(doc.Content); i += 2 {
		k, v := doc.Content[i].Value, deref(doc.Content[i+1])
		switch k {
		case "version":
			if v == nil || v.Kind != yaml.ScalarNode {
				return false
			}
			hasVersion = true
		case "base_locale":
			if v == nil || v.Kind != yaml.ScalarNode || v.Value == "" {
				return false
			}
			hasBaseLocale = true
		case "assets":
			if v == nil || v.Kind != yaml.MappingNode {
				return false
			}
			for _, entry := range pairs(v) {
				if entry[1] == nil || entry[1].Kind != yaml.MappingNode {
					return false
				}
			}
			hasAssets = len(v.Content) > 0
		case "groups":
			if v == nil || v.Kind != yaml.MappingNode {
				return false
			}
		default:
			return false
		}
	}
	return hasVersion && (hasBaseLocale || hasAssets)
}

// assetManifestRefs records the per-locale variant file path references in an l10n.AssetManifest document.
func (p *Project) assetManifestRefs(f *File, doc *yaml.Node) {
	for _, entry := range pairs(field(doc, "assets")) {
		for _, variant := range pairs(entry[1]) {
			p.ref(f, variant[1], FieldAssetVariant)
		}
	}
}

// isGridMapName reports whether name is a 3D grid map file by its name, *.gridmap.yaml or *.gridmap.yml.
func isGridMapName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".gridmap.yaml") || strings.HasSuffix(lower, ".gridmap.yml")
}

// isVoxelName reports whether name is a voxel world file by its name, *.voxel.yaml or *.voxel.yml.
func isVoxelName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".voxel.yaml") || strings.HasSuffix(lower, ".voxel.yml")
}

// isStatesName reports whether name is a sprite state machine file, *.states.yaml or *.states.yml.
func isStatesName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".states.yaml") || strings.HasSuffix(lower, ".states.yml")
}

// isResourceKind reports whether n is a scalar naming a resource type.
func isResourceKind(n *yaml.Node) bool {
	return n != nil && n.Kind == yaml.ScalarNode && slices.Contains(resource.Kinds(), resource.Kind(n.Value))
}

// add records f and its uid. An empty or null uid, which sceneformat and resource read as no uid, is kept as f.uid without f.UID, so that game index fills it in.
func (p *Project) add(f *File) {
	if f.Kind == KindScene || f.Kind == KindPrefab || f.Kind == KindResource || f.Kind == KindScreen || f.Kind == KindStates {
		k, n := entry(f.doc, "uid")
		switch {
		case n == nil || n.Kind != yaml.ScalarNode:
		case resource.ValidUID(n.Value):
			f.UID, f.uid, f.uidKey = n.Value, n, k
			p.uids[f.UID] = append(p.uids[f.UID], f.Path)
			slices.Sort(p.uids[f.UID])
		case n.Value == "" || n.Tag == "!!null":
			f.uid, f.uidKey = n, k
		}
	}
	p.Files = append(p.Files, f)
	p.files[f.Path] = f
}

// sceneRefs records the references of the scene document doc.
func (p *Project) sceneRefs(f *File, doc *yaml.Node) {
	p.ref(f, field(doc, "inherits"), FieldInherits)
	for _, dl := range items(field(doc, "dataLayers")) {
		p.ref(f, field(dl, "file"), FieldDataLayer)
	}
	// game navmesh writes the navigation mesh file, so it need not exist yet.
	if r := p.ref(f, field(doc, "navMesh"), FieldNavMesh); r != nil {
		r.Output = true
	}
	p.ref(f, field(doc, "lightmaps"), FieldLightmaps)
	if env := field(doc, "environment"); env != nil {
		if sky := field(env, "sky"); sky != nil {
			p.ref(f, field(sky, "hdr"), FieldSkyHDR)
		}
		if adj := field(env, "adjustments"); adj != nil {
			p.ref(f, field(adj, "lut"), FieldColorLUT)
		}
	}
	for _, kv := range pairs(field(doc, "tilemaps")) {
		p.tilemapRefs(f, kv[1])
	}
	for _, kv := range pairs(field(doc, "layerOverrides")) {
		p.tilemapRefs(f, field(kv[1], "tilemap"))
	}
	for _, kv := range pairs(field(doc, "overrides")) {
		if pf := field(kv[1], "prefab"); p.isPrefabFileRef(f.Root, pf) {
			p.ref(f, pf, FieldPrefab)
		}
		p.ref(f, field(kv[1], "material"), FieldMaterial)
		p.ref(f, field(kv[1], "model"), FieldModel)
		p.ref(f, field(kv[1], "gridMap"), FieldGridMap)
		p.ref(f, field(kv[1], "terrain"), FieldTerrain)
		p.animatorRefs(f, field(kv[1], "components"))
		p.ref(f, field(field(kv[1], "particles"), "file"), FieldParticles)
		p.ref(f, field(field(kv[1], "particles"), "effect"), FieldParticles)
		p.ref(f, field(field(kv[1], "particles3d"), "file"), FieldParticles3D)
		p.ref(f, field(field(kv[1], "particles3d"), "effect"), FieldParticles3D)
		p.ref(f, field(field(kv[1], "reflectionProbe"), "cubemap"), FieldReflectionProbe)
		p.ref(f, field(field(kv[1], "lightProbeGrid"), "data"), FieldLightProbeGrid)
		p.ref(f, field(field(kv[1], "csg"), "font"), FieldCSGFont)
		p.ref(f, field(field(kv[1], "occluder"), "model"), FieldOccluderModel)
		p.ref(f, field(field(kv[1], "label3d"), "font"), FieldLabel3DFont)
		p.ref(f, field(field(kv[1], "sprite3d"), "texture"), FieldSprite3DTexture)
		p.ref(f, field(field(kv[1], "light"), "projector"), FieldLightProjector)
		p.fogVolumeRefs(f, kv[1])
		p.skeletalComponentRef(f, kv[1])
		p.soundEmitterRefs(f, kv[1])
		p.componentFieldRefs(f, field(kv[1], "components"))
	}
	p.sceneParameterDeclRefs(f, field(doc, "parameters"))
	for _, l := range items(field(doc, "layers")) {
		p.tilemapRefs(f, field(l, "tilemap"))
		p.objectRefs(f, field(l, "objects"), 0)
	}
}

// tilemapRefs records the references of the scene tilemap tm: its source and the YAML tileset a layered grid names.
func (p *Project) tilemapRefs(f *File, tm *yaml.Node) {
	p.ref(f, field(tm, "source"), FieldTilemapSource)
	p.ref(f, field(tm, "tilesetFile"), FieldTilesetFile)
}

// isTilesetName reports whether name is a YAML tileset by its name, *.tileset.yaml or *.tileset.yml.
func isTilesetName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".tileset.yaml") || strings.HasSuffix(lower, ".tileset.yml")
}

// isTerrainName reports whether name is a YAML 3D terrain definition by its name, *.terrain.yaml or *.terrain.yml.
func isTerrainName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".terrain.yaml") || strings.HasSuffix(lower, ".terrain.yml")
}

// isLightmapsName reports whether name is a baked scene lightmap sidecar by its name, *.lightmaps.yaml or *.lightmaps.yml.
func isLightmapsName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".lightmaps.yaml") || strings.HasSuffix(lower, ".lightmaps.yml")
}

// terrainRefs records the asset references of a *.terrain.yaml document: its heightmap, splat maps, macro variation textures, per-layer materials/weight maps/textures, and foliage meshes/materials/density maps.
func (p *Project) terrainRefs(f *File, doc *yaml.Node) {
	p.ref(f, field(doc, "heightmap"), FieldTerrainHeightmap)
	for _, sm := range items(field(doc, "splatMaps")) {
		p.ref(f, sm, FieldTerrainSplatMap)
	}
	if mc := field(doc, "macro"); mc != nil {
		p.ref(f, field(mc, "variationAlbedo"), FieldTerrainTexture)
		p.ref(f, field(mc, "variationNormal"), FieldTerrainTexture)
	}
	for _, l := range items(field(doc, "layers")) {
		p.ref(f, field(l, "material"), FieldMaterial)
		p.ref(f, field(l, "weightMap"), FieldTerrainWeightMap)
		p.ref(f, field(l, "albedo"), FieldTerrainTexture)
		p.ref(f, field(l, "normal"), FieldTerrainTexture)
		p.ref(f, field(l, "metallicRoughness"), FieldTerrainTexture)
		p.ref(f, field(l, "height"), FieldTerrainTexture)
	}
	for _, fl := range items(field(doc, "foliage")) {
		p.ref(f, field(fl, "mesh"), FieldTerrainMesh)
		p.ref(f, field(fl, "material"), FieldMaterial)
		p.ref(f, field(fl, "densityMap"), FieldTerrainDensity)
	}
}

// maxDepth bounds how deep objectRefs follows children, well past sceneformat.MaxObjectDepth, so a hostile file cannot exhaust the stack.
const maxDepth = 1024

// objectRefs records the references of the objects in the sequence objs and their children.
func (p *Project) objectRefs(f *File, objs *yaml.Node, depth int) {
	if depth > maxDepth {
		return
	}
	for _, o := range items(objs) {
		p.ref(f, field(o, "scene"), FieldScene)
		if pf := field(o, "prefab"); p.isPrefabFileRef(f.Root, pf) {
			p.ref(f, pf, FieldPrefab)
		}
		p.ref(f, field(o, "material"), FieldMaterial)
		p.ref(f, field(o, "model"), FieldModel)
		p.ref(f, field(o, "gridMap"), FieldGridMap)
		p.ref(f, field(o, "terrain"), FieldTerrain)
		p.animatorRefs(f, field(o, "components"))
		p.ref(f, field(field(o, "particles"), "file"), FieldParticles)
		p.ref(f, field(field(o, "particles"), "effect"), FieldParticles)
		p.ref(f, field(field(o, "particles3d"), "file"), FieldParticles3D)
		p.ref(f, field(field(o, "particles3d"), "effect"), FieldParticles3D)
		p.ref(f, field(field(o, "reflectionProbe"), "cubemap"), FieldReflectionProbe)
		p.ref(f, field(field(o, "lightProbeGrid"), "data"), FieldLightProbeGrid)
		p.ref(f, field(field(o, "csg"), "font"), FieldCSGFont)
		p.ref(f, field(field(o, "occluder"), "model"), FieldOccluderModel)
		p.ref(f, field(field(o, "label3d"), "font"), FieldLabel3DFont)
		p.ref(f, field(field(o, "sprite3d"), "texture"), FieldSprite3DTexture)
		p.ref(f, field(field(o, "light"), "projector"), FieldLightProjector)
		p.fogVolumeRefs(f, o)
		p.skeletalComponentRef(f, o)
		p.soundEmitterRefs(f, o)
		p.componentFieldRefs(f, field(o, "components"))
		for _, kv := range pairs(field(o, "overrides")) {
			if pf := field(kv[1], "prefab"); p.isPrefabFileRef(f.Root, pf) {
				p.ref(f, pf, FieldPrefab)
			}
			p.ref(f, field(kv[1], "material"), FieldMaterial)
			p.ref(f, field(kv[1], "model"), FieldModel)
			p.ref(f, field(kv[1], "gridMap"), FieldGridMap)
			p.ref(f, field(kv[1], "terrain"), FieldTerrain)
			p.animatorRefs(f, field(kv[1], "components"))
			p.ref(f, field(field(kv[1], "particles"), "file"), FieldParticles)
			p.ref(f, field(field(kv[1], "particles"), "effect"), FieldParticles)
			p.ref(f, field(field(kv[1], "particles3d"), "file"), FieldParticles3D)
			p.ref(f, field(field(kv[1], "particles3d"), "effect"), FieldParticles3D)
			p.ref(f, field(field(kv[1], "reflectionProbe"), "cubemap"), FieldReflectionProbe)
			p.ref(f, field(field(kv[1], "lightProbeGrid"), "data"), FieldLightProbeGrid)
			p.ref(f, field(field(kv[1], "csg"), "font"), FieldCSGFont)
			p.ref(f, field(field(kv[1], "occluder"), "model"), FieldOccluderModel)
			p.ref(f, field(field(kv[1], "label3d"), "font"), FieldLabel3DFont)
			p.ref(f, field(field(kv[1], "sprite3d"), "texture"), FieldSprite3DTexture)
			p.ref(f, field(field(kv[1], "light"), "projector"), FieldLightProjector)
			p.fogVolumeRefs(f, kv[1])
			p.skeletalComponentRef(f, kv[1])
			p.soundEmitterRefs(f, kv[1])
			p.componentFieldRefs(f, field(kv[1], "components"))
		}
		p.objectRefs(f, field(o, "children"), depth+1)
	}
}

func (p *Project) fogVolumeRefs(f *File, obj *yaml.Node) {
	fv := field(obj, "fogVolume")
	p.ref(f, field(field(fv, "densityGrid"), "path"), FieldFogVolumeGrid)
	p.ref(f, field(field(fv, "temperatureGrid"), "path"), FieldFogVolumeGrid)
	p.ref(f, field(field(fv, "flameGrid"), "path"), FieldFogVolumeGrid)
}

func (p *Project) skeletalComponentRef(f *File, obj *yaml.Node) {
	comps := field(obj, "components")
	skel := field(comps, "skeletal")
	p.ref(f, field(skel, "rig"), FieldSkeletalRig)
}

func (p *Project) soundEmitterRefs(f *File, obj *yaml.Node) {
	p.ref(f, field(field(obj, "sound"), "sound"), FieldSound)
	comps := field(obj, "components")
	snd := field(comps, "sound")
	p.ref(f, field(snd, "sound"), FieldSound)
}

// componentFieldRefs records scene and resource file references written in an object's or override's components mapping.
// When ScanOptions.Components registers the component type, only its declared FieldScene and FieldResource fields are recorded.
// Otherwise, scalar string fields holding known project scene/resource paths, indexed paths, or existing project files are recorded so CLI tools such as game mv and game index rewrite them without needing the game's Go registry.
func (p *Project) componentFieldRefs(f *File, comps *yaml.Node) {
	for _, compKV := range pairs(comps) {
		compName := compKV[0].Value
		compNode := deref(compKV[1])
		if compNode == nil || compNode.Kind != yaml.MappingNode {
			continue
		}
		if p.components != nil {
			if ct, ok := p.components.Lookup(compName); ok {
				for _, fKV := range pairs(compNode) {
					fname := fKV[0].Value
					if (compName == "animator" && fname == "states") || (compName == "skeletal" && fname == "rig") || (compName == "sound" && fname == "sound") {
						continue
					}
					fieldDef, ok := ct.Field(fname)
					if !ok {
						continue
					}
					switch fieldDef.Kind {
					case sceneformat.FieldScene:
						p.ref(f, fKV[1], FieldComponentScene)
					case sceneformat.FieldResource:
						p.ref(f, fKV[1], FieldComponentResource)
					}
				}
				continue
			}
		}
		for _, fKV := range pairs(compNode) {
			fname := fKV[0].Value
			if (compName == "animator" && fname == "states") || (compName == "skeletal" && fname == "rig") || (compName == "sound" && fname == "sound") {
				continue
			}
			n := deref(fKV[1])
			if n == nil || n.Kind != yaml.ScalarNode || n.Value == "" || (n.Tag != "" && n.Tag != "!!str") {
				continue
			}
			if !validPath(n.Value) || hasVolume(n.Value) || hasScheme(n.Value) {
				continue
			}
			if isSceneName(n.Value) {
				p.ref(f, n, FieldComponentScene)
				continue
			}
			target := path.Join(f.Root, n.Value)
			_, indexed := p.indexes[f.Root].Lookup(strings.TrimPrefix(target, rootPrefix(f.Root)))
			if isKnownProjectYAMLRef(n.Value) || indexed || (p.exists[target] && p.isComponentResourceFile(target)) {
				p.ref(f, n, FieldComponentResource)
			}
		}
	}
}

func (p *Project) isComponentResourceFile(target string) bool {
	if p.IsAsset(target) {
		return true
	}
	base := strings.ToLower(path.Base(target))
	switch base {
	case project.FileName, project.NSGoFileName, "mod.yaml", "mod.yml", "plugin.yaml", "plugin.yml", "index.yaml", "index.yml":
		return false
	}
	lower := strings.ToLower(target)
	if strings.HasSuffix(lower, ".import.yaml") || strings.HasSuffix(lower, ".import.yml") ||
		strings.HasSuffix(lower, ".source.yaml") || strings.HasSuffix(lower, ".source.yml") {
		return false
	}
	switch strings.ToLower(path.Ext(lower)) {
	case ".yaml", ".yml", ".json", ".tmj", ".tmx", ".ldtk", ".hdr", ".svg", ".exr", ".dds", ".tga":
		return true
	default:
		return false
	}
}

// screenRefs records fragment screen paths, sprite path references, and localization key usages
// in a *.screen.yaml node tree, including per-use overrides on instanced fragments.
func (p *Project) screenRefs(f *File, nodes *yaml.Node, depth int) {
	if depth > maxDepth {
		return
	}
	for _, n := range items(nodes) {
		p.screenNodeRef(f, n, depth)
	}
}

func (p *Project) screenNodeRef(f *File, n *yaml.Node, depth int) {
	if n == nil || depth > maxDepth {
		return
	}
	p.ref(f, field(n, "screen"), FieldScreen)
	if kind := field(n, "type"); kind != nil && kind.Value == "list" {
		p.ref(f, field(n, "item"), FieldScreen)
	}
	p.ref(f, field(n, "sprite"), FieldScreenSprite)
	p.ref(f, field(n, "under"), FieldScreenSprite)
	p.ref(f, field(n, "progress"), FieldScreenSprite)
	p.ref(f, field(n, "over"), FieldScreenSprite)
	var nodeID string
	if idNode := field(n, "id"); idNode != nil && idNode.Kind == yaml.ScalarNode {
		nodeID = idNode.Value
	}
	p.textKeyRef(f, field(n, "textKey"), FieldTextKey, nodeID)
	p.textKeyRef(f, field(n, "placeholderKey"), FieldTextKey, nodeID)
	p.textKeyRef(f, field(n, "titleKey"), FieldTextKey, nodeID)
	p.textKeyRef(f, field(n, "messageKey"), FieldTextKey, nodeID)
	if kind := field(n, "type"); kind != nil && kind.Value == "prompt" {
		p.textKeyRef(f, field(n, "label"), FieldTextKey, nodeID)
	}
	for _, kv := range pairs(field(n, "overrides")) {
		targetID := kv[0].Value
		ov := kv[1]
		fullID := nodeID
		if nodeID != "" && targetID != "" {
			fullID = nodeID + "/" + targetID
		} else if targetID != "" {
			fullID = targetID
		}
		p.ref(f, field(ov, "sprite"), FieldScreenSprite)
		p.ref(f, field(ov, "under"), FieldScreenSprite)
		p.ref(f, field(ov, "progress"), FieldScreenSprite)
		p.ref(f, field(ov, "over"), FieldScreenSprite)
		p.textKeyRef(f, field(ov, "textKey"), FieldTextKey, fullID)
		p.textKeyRef(f, field(ov, "placeholderKey"), FieldTextKey, fullID)
		p.textKeyRef(f, field(ov, "titleKey"), FieldTextKey, fullID)
		p.textKeyRef(f, field(ov, "messageKey"), FieldTextKey, fullID)
		p.textKeyRef(f, field(ov, "label"), FieldTextKey, fullID)
	}
	// State values use the same per-node override shape as instanced-node
	// overrides, nested under states.<set>.values.<value>. Walk those
	// mappings so their sprite and localization references participate in
	// scans and rewrites as ordinary screen references.
	for _, setKV := range pairs(field(n, "states")) {
		set := setKV[1]
		for _, valueKV := range pairs(field(set, "values")) {
			for _, targetKV := range pairs(valueKV[1]) {
				targetID := targetKV[0].Value
				ov := targetKV[1]
				p.ref(f, field(ov, "sprite"), FieldScreenSprite)
				p.ref(f, field(ov, "under"), FieldScreenSprite)
				p.ref(f, field(ov, "progress"), FieldScreenSprite)
				p.ref(f, field(ov, "over"), FieldScreenSprite)
				p.textKeyRef(f, field(ov, "textKey"), FieldTextKey, targetID)
				p.textKeyRef(f, field(ov, "placeholderKey"), FieldTextKey, targetID)
				p.textKeyRef(f, field(ov, "titleKey"), FieldTextKey, targetID)
				p.textKeyRef(f, field(ov, "messageKey"), FieldTextKey, targetID)
				p.textKeyRef(f, field(ov, "label"), FieldTextKey, targetID)
			}
		}
	}
	if child := field(n, "child"); child != nil {
		p.screenNodeRef(f, child, depth+1)
	}
	for _, tab := range items(field(n, "tabs")) {
		tabID := nodeID
		if tabIDNode := field(tab, "id"); tabIDNode != nil && tabIDNode.Kind == yaml.ScalarNode && tabIDNode.Value != "" {
			if nodeID != "" {
				tabID = nodeID + "/" + tabIDNode.Value
			} else {
				tabID = tabIDNode.Value
			}
		}
		p.textKeyRef(f, field(tab, "textKey"), FieldTextKey, tabID)
		if tabChild := field(tab, "child"); tabChild != nil {
			p.screenNodeRef(f, tabChild, depth+1)
		}
	}
	for _, setKV := range pairs(field(n, "states")) {
		for _, valKV := range pairs(field(setKV[1], "values")) {
			for _, targetKV := range pairs(valKV[1]) {
				targetID := ""
				if targetKV[0] != nil && targetKV[0].Kind == yaml.ScalarNode {
					targetID = targetKV[0].Value
				}
				p.ref(f, field(targetKV[1], "sprite"), FieldScreenSprite)
				p.textKeyRef(f, field(targetKV[1], "textKey"), FieldTextKey, targetID)
			}
		}
	}
	p.screenRefs(f, field(n, "children"), depth+1)
}

// stringTableKeys records localization key definitions in an l10n YAML string table's strings and plurals maps.
func (p *Project) stringTableKeys(f *File, doc *yaml.Node) {
	for _, kv := range pairs(field(doc, "strings")) {
		p.textKeyRef(f, kv[0], FieldStringKey, "")
	}
	for _, kv := range pairs(field(doc, "plurals")) {
		p.textKeyRef(f, kv[0], FieldPluralKey, "")
	}
}

// textKeyRef records a localization key scalar occurrence in f.
func (p *Project) textKeyRef(f *File, n *yaml.Node, what, nodeID string) *TextKeyRef {
	r, ok := buildTextKeyRef(f, n, what, nodeID)
	if !ok {
		return nil
	}
	p.TextKeys = append(p.TextKeys, r)
	return &p.TextKeys[len(p.TextKeys)-1]
}

func buildTextKeyRef(f *File, n *yaml.Node, what, nodeID string) (TextKeyRef, bool) {
	if n == nil || n.Kind != yaml.ScalarNode || n.Value == "" || (n.Tag != "" && n.Tag != "!!str") {
		return TextKeyRef{}, false
	}
	r := TextKeyRef{File: f.Path, Line: n.Line, Column: n.Column, Field: what, Key: n.Value, NodeID: nodeID}
	if s, err := yamlSpan(f.data, f.starts, n); err == nil {
		r.span = s
	} else {
		r.span = span{start: -1}
	}
	return r, true
}

// TextKeyUsages returns every occurrence of key in the scanned project across screen files and string tables, in file and line order.
func (p *Project) TextKeyUsages(key string) []TextKeyRef {
	var out []TextKeyRef
	for _, r := range p.TextKeys {
		if r.Key == key {
			out = append(out, r)
		}
	}
	return out
}

func (p *Project) animatorRefs(f *File, comps *yaml.Node) {
	if anim := field(comps, "animator"); anim != nil {
		p.ref(f, field(anim, "states"), FieldStates)
	}
}

// ref records the root-relative reference whose value is the node n of f, when n is a non-empty string, and returns it, or nil.
func (p *Project) ref(f *File, n *yaml.Node, what string) *Ref {
	if n == nil || n.Kind != yaml.ScalarNode || n.Value == "" || (n.Tag != "" && n.Tag != "!!str") {
		return nil
	}
	r := Ref{File: f.Path, Line: n.Line, Column: n.Column, Field: what, Value: n.Value}
	if s, err := yamlSpan(f.data, f.starts, n); err == nil {
		r.span = s
	} else {
		r.span = span{start: -1}
	}
	if validPath(n.Value) {
		r.Target = path.Join(f.Root, n.Value)
	}
	p.Refs = append(p.Refs, r)
	return &p.Refs[len(p.Refs)-1]
}

// fileRef records the reference whose value is the node n of f and is relative to f's directory rather than to the project root (Ref.FromFile), when n is a non-empty string, and returns it, or nil.
func (p *Project) fileRef(f *File, n *yaml.Node, what string) *Ref {
	if n == nil || n.Kind != yaml.ScalarNode || n.Value == "" || (n.Tag != "" && n.Tag != "!!str") {
		return nil
	}
	r := Ref{File: f.Path, Line: n.Line, Column: n.Column, Field: what, Value: n.Value, FromFile: true}
	if s, err := yamlSpan(f.data, f.starts, n); err == nil {
		r.span = s
	} else {
		r.span = span{start: -1}
	}
	if target, ok := resolveFrom(path.Dir(f.Path), n.Value); ok {
		r.Target = target
	}
	p.Refs = append(p.Refs, r)
	return &p.Refs[len(p.Refs)-1]
}

// field returns the value of key in the mapping n, following aliases, or nil.
func field(n *yaml.Node, key string) *yaml.Node {
	_, v := entry(n, key)
	return v
}

// entry returns the key node and the value of key in the mapping n, following aliases, or nils.
func entry(n *yaml.Node, key string) (k, v *yaml.Node) {
	n = deref(n)
	if n == nil || n.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i], deref(n.Content[i+1])
		}
	}
	return nil, nil
}

// items returns the items of the sequence n, or nil.
func items(n *yaml.Node) []*yaml.Node {
	n = deref(n)
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}
	out := make([]*yaml.Node, len(n.Content))
	for i, c := range n.Content {
		out[i] = deref(c)
	}
	return out
}

// pairs returns the key and value of each entry of the mapping n, or nil.
func pairs(n *yaml.Node) [][2]*yaml.Node {
	n = deref(n)
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	var out [][2]*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		out = append(out, [2]*yaml.Node{n.Content[i], deref(n.Content[i+1])})
	}
	return out
}

func deref(n *yaml.Node) *yaml.Node {
	for range maxDepth {
		if n == nil || n.Kind != yaml.AliasNode {
			return n
		}
		n = n.Alias
	}
	return nil
}

// formatAtlas is the format readJSON reads a sprite atlas as.
const formatAtlas = "atlas"

// jsonFields are the paths, with "*" for any index or key and "**" for any run of layers' groups, of the string values in Tiled and LDtk files, glTF models and sprite atlases that name a file relative to the file. format is the extension of the Tiled, LDtk or glTF file, ".tsj" also for a tileset named .json, or formatAtlas.
var jsonFields = []struct {
	format string
	path   []string
	field  string
}{
	{".tmj", []string{"tilesets", "*", "source"}, FieldExternalTileset},
	{".tmj", []string{"tilesets", "*", "image"}, FieldTilesetImage},
	{".tmj", []string{"tilesets", "*", "tiles", "*", "image"}, FieldTileImage},
	{".tmj", []string{"**", "image"}, FieldImageLayer},
	{".tsj", []string{"image"}, FieldTilesetImage},
	{".tsj", []string{"tiles", "*", "image"}, FieldTileImage},
	{".ldtk", []string{"defs", "tilesets", "*", "relPath"}, FieldTilesetImage},
	{".ldtk", []string{"levels", "*", "bgRelPath"}, FieldLevelBackground},
	{".ldtk", []string{"levels", "*", "externalRelPath"}, FieldExternalLevel},
	{formatAtlas, []string{"meta", "image"}, FieldAtlasImage},
	{".gltf", []string{"buffers", "*", "uri"}, FieldModelBuffer},
	{".gltf", []string{"images", "*", "uri"}, FieldModelImage},
}

// matchJSON reports whether path matches pattern: "*" matches one step, and a leading "**" matches one or more "layers", index pairs, as Tiled nests group layers.
func matchJSON(pattern, path []string) bool {
	if len(pattern) > 0 && pattern[0] == "**" {
		rest := pattern[1:]
		n := len(path) - len(rest)
		if n < 2 || n%2 != 0 {
			return false
		}
		for i := 0; i < n; i += 2 {
			if path[i] != "layers" {
				return false
			}
		}
		return matchJSON(rest, path[n:])
	}
	if len(pattern) != len(path) {
		return false
	}
	for i := range pattern {
		if pattern[i] != "*" && pattern[i] != path[i] {
			return false
		}
	}
	return true
}

// readJSON reads the references of the Tiled or LDtk file, glTF model or sprite atlas at name, read as format, one of jsonFields' formats. A glTF buffer or image held in a data URI names no file and is not a reference.
func (p *Project) readJSON(name, format string) {
	data, err := fs.ReadFile(p.fsys, name)
	if err != nil {
		return
	}
	kind := KindTiled
	switch format {
	case ".ldtk":
		kind = KindLDtk
	case formatAtlas:
		kind = KindAtlas
	case ".gltf":
		kind = KindGLTF
	}
	f := &File{Path: name, Kind: kind, data: data, starts: lineStarts(data), Root: p.Root(name)}
	var refs []Ref
	err = jsonStrings(data, func(jp []string, s span, value string) {
		if value == "" || (format == ".gltf" && strings.HasPrefix(value, "data:")) {
			return
		}
		for _, jf := range jsonFields {
			if jf.format != format || !matchJSON(jf.path, jp) {
				continue
			}
			line, col := position(data, f.starts, s.start)
			r := Ref{File: name, Line: line, Column: col, Field: jf.field, Value: value, FromFile: true, span: s}
			target := value
			if format == ".gltf" {
				// A glTF URI is percent-encoded, as gltf.LoadFS reads it.
				r.uri = true
				if u, err := url.PathUnescape(value); err == nil {
					target = u
				}
			}
			r.Target, _ = resolveFrom(path.Dir(name), target)
			refs = append(refs, r)
			return
		}
	})
	if err != nil {
		return
	}
	p.add(f)
	p.Refs = append(p.Refs, refs...)
}

// isAtlas reports whether the JSON file at name is a sprite atlas: an object with top-level frames, an object or array, and meta, an object, as package tooling/assetcheck finds atlases.
func isAtlas(fsys fs.FS, name string) bool {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return false
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(data, &top) != nil {
		return false
	}
	frames, meta := bytes.TrimSpace(top["frames"]), bytes.TrimSpace(top["meta"])
	return len(frames) > 0 && (frames[0] == '{' || frames[0] == '[') && len(meta) > 0 && meta[0] == '{'
}

// resolveFrom joins ref, a path written in a file, to dir, the directory it is relative to, and returns the slash-separated path in the scanned directory, or false when ref cannot name a file there.
func resolveFrom(dir, ref string) (string, bool) {
	if strings.ContainsRune(ref, '\\') || path.IsAbs(ref) || hasVolume(ref) || hasScheme(ref) {
		return "", false
	}
	p := path.Join(dir, ref)
	if !validPath(p) {
		return "", false
	}
	return p, true
}

// hasVolume reports whether ref starts with a Windows drive letter, such as C:.
func hasVolume(ref string) bool {
	return len(ref) >= 2 && ref[1] == ':' && ('a' <= ref[0]|0x20 && ref[0]|0x20 <= 'z')
}

// hasScheme reports whether ref starts with a URI scheme of two or more letters, such as asset: or https:.
func hasScheme(ref string) bool {
	i := strings.IndexByte(ref, ':')
	if i < 2 {
		return false
	}
	for j := range i {
		b := ref[j]
		letter := 'a' <= b|0x20 && b|0x20 <= 'z'
		if !letter && (j == 0 || !('0' <= b && b <= '9' || b == '+' || b == '-' || b == '.')) {
			return false
		}
	}
	return true
}

// RelPath returns how a file in dir, or at the project root dir, writes the path of target: target relative to dir, with ".." for each directory up, both slash-separated paths in the same file system.
func RelPath(dir, target string) string {
	if dir == "." {
		return target
	}
	d, t := strings.Split(dir, "/"), strings.Split(target, "/")
	i := 0
	for i < len(d) && i < len(t)-1 && d[i] == t[i] {
		i++
	}
	return strings.Repeat("../", len(d)-i) + strings.Join(t[i:], "/")
}

// sha returns the SHA-256 of the file at name, reading it once, with CRLF normalized to LF for text files.
func (p *Project) sha(name string) (string, error) {
	if h, ok := p.hashes[name]; ok {
		return h, nil
	}
	data, err := fs.ReadFile(p.fsys, name)
	if err != nil {
		return "", err
	}
	h := hashContent(name, data)
	p.hashes[name] = h
	return h, nil
}

// Moved returns where the file at target, a path the scan found no file at, is now, as the project index at its root says: the scene or resource file holding the uid the index lists for target, or else the only file in the project with target's extension and the contents the index lists for it that the index does not list itself. It returns false when the index does not list target or the file cannot be found again.
func (p *Project) Moved(target string) (string, bool) {
	if p.exists[target] {
		return "", false
	}
	root := p.Root(target)
	ix := p.indexes[root]
	e, ok := ix.Lookup(strings.TrimPrefix(target, rootPrefix(root)))
	if !ok {
		return "", false
	}
	if e.UID != "" {
		var found []string
		holders := p.uids[e.UID]
		if len(holders) == 0 {
			// A scene not named *.scene.yaml that no reference names any more was not read; find the uid among the other YAML files.
			holders = p.otherUIDs()[e.UID]
		}
		for _, h := range holders {
			if p.Root(h) == root {
				found = append(found, h)
			}
		}
		if len(found) == 1 {
			return found[0], true
		}
		return "", false
	}
	ext := strings.ToLower(path.Ext(target))
	var found string
	for _, c := range p.paths {
		if strings.ToLower(path.Ext(c)) != ext || p.Root(c) != root {
			continue
		}
		if _, listed := ix.Lookup(strings.TrimPrefix(c, rootPrefix(root))); listed {
			continue
		}
		if h, err := p.sha(c); err != nil || h != e.SHA256 {
			continue
		}
		if found != "" {
			return "", false
		}
		found = c
	}
	return found, found != ""
}

// otherUIDs returns the files holding each uid among the YAML files Scan did not read, reading them the first time.
func (p *Project) otherUIDs() map[string][]string {
	if p.pendingUIDs != nil {
		return p.pendingUIDs
	}
	p.pendingUIDs = make(map[string][]string)
	for _, name := range p.pending {
		data, err := fs.ReadFile(p.fsys, name)
		if err != nil {
			continue
		}
		var root yaml.Node
		if yaml.Unmarshal(data, &root) != nil || len(root.Content) == 0 {
			continue
		}
		if n := field(root.Content[0], "uid"); n != nil && n.Kind == yaml.ScalarNode && resource.ValidUID(n.Value) && field(root.Content[0], "version") != nil {
			p.pendingUIDs[n.Value] = append(p.pendingUIDs[n.Value], name)
		}
	}
	return p.pendingUIDs
}

// pendingUID returns the uid of name when it is one of the YAML files Scan did not read and holds a uid, or "".
func (p *Project) pendingUID(name string) string {
	for id, holders := range p.otherUIDs() {
		if slices.Contains(holders, name) {
			return id
		}
	}
	return ""
}

// rootPrefix returns what a path inside root starts with: "" for the scanned directory, else root and a slash.
func rootPrefix(root string) string {
	if root == "." {
		return ""
	}
	return root + "/"
}

// Check returns the problems Scan found and every reference to a file that is not there, at the file and line that holds the reference, saying where the file went when Moved finds it. Problems are sorted by file, then line, then message.
func (p *Project) Check() []Problem {
	out := slices.Clone(p.Problems)
	for _, r := range p.Refs {
		if r.Target == "" || r.Output || p.Found(r) {
			continue
		}
		msg := fmt.Sprintf("%s %q: not found", r.Field, r.Value)
		if hint := p.MovedHint(r); hint != "" {
			msg += "; " + hint
		}
		out = append(out, Problem{File: r.File, Line: r.Line, Message: msg})
	}
	slices.SortFunc(out, func(a, b Problem) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Message, b.Message))
	})
	return slices.Compact(out)
}

// Found reports whether r names something that was there when Scan walked the directory: a file, or a folder when r.Dir is set.
func (p *Project) Found(r Ref) bool {
	if r.Dir {
		return p.dirs[r.Target]
	}
	return p.exists[r.Target]
}

// MovedHint returns what to tell a person about r when its target is gone and Moved finds it, such as `it moved to "materials/rock.material.yaml"; run game index to update the reference`, or "" when Moved does not find it.
func (p *Project) MovedHint(r Ref) string {
	if r.Target == "" || r.Dir || r.implied || r.Field == FieldGoEmbed {
		return ""
	}
	to, ok := p.Moved(r.Target)
	if !ok {
		return ""
	}
	return fmt.Sprintf("it moved to %q; run game index to update the reference", p.valueFor(r, r.File, to))
}

// uriFor returns the percent-encoded URI reference of the relative path rel, keeping value, the URI written now, when it already names rel, so that a reference whose path does not change keeps its spelling.
func uriFor(value, rel string) string {
	if u, err := url.PathUnescape(value); err == nil && u == rel {
		return value
	}
	segs := strings.Split(rel, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

// valueFor returns how r, held by the file now at file, writes the path of target.
func (p *Project) valueFor(r Ref, file, target string) string {
	if r.FromFile {
		rel := RelPath(path.Dir(file), target)
		if r.uri {
			return uriFor(r.Value, rel)
		}
		return rel
	}
	return strings.TrimPrefix(target, rootPrefix(p.Root(r.File)))
}
