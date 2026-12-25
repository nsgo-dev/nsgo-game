// Package assetcheck is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package assetcheck checks a game's scene files, Tiled and LDtk maps and sprite atlases, and the references between them, and reports each problem with the file and line that holds it. The game check command runs it, so a broken reference fails in CI instead of when a player reaches the level.
//
// Check walks a directory and reads:
//
//   - scenes, files named *.scene.yaml or *.scene.yml and prefab files (*.prefab.yaml or *.prefab.yml) shaped like a scene (refs.File.SceneShaped), parsed and validated by sceneformat, whose tilemap sources (Tiled .tmj and .tmx maps and LDtk .ldtk projects, with the level they name), YAML tilesets, the chunk files of streamed tilemaps (sceneformat.TilemapDoc.Chunks), sprite and tileset atlases and materials must exist and load, whose models (.gltf, .glb, .obj or .stl) must exist and load with gltf.LoadModelFS and hold the node or mesh an object names (with a warning for a skinned model whose vertices have more than four joint influences across JOINTS_n / WEIGHTS_n, which keep only their four largest, and for a coarser _LOD<n> sibling of a skinned node that is rigid or skinned to a joint the finest level's skin lacks, which scenemodel does not draw), whose sprite frames and tile IDs must be in their atlases and tilesets, which must resolve with sceneformat.Resolve when they instance or inherit other scenes, whose occluder2d and navregion2d components should name a physicsLayer that a tileset of the tilemaps they read has (a warning), and whose connections must name objects of the scene, counting the objects the scenes it instances and inherits bring, and, given the game's component types (Options.Components), events and handlers those objects' components declare;
//   - YAML tilesets, files named *.tileset.yaml or *.tileset.yml, parsed and validated by tilemap.ParseTileset, whose grid image must exist and be large enough for their columns and tile count, or whose atlas must exist and hold their frames;
//   - cutscenes, files named *.cutscene.yaml or *.cutscene.yml, parsed and validated by cutscene, whose video or timeline audio sources and scene file must exist, whose actor and camera target object IDs must exist in the referenced scene, and whose dialogue line IDs must exist in the project's localization YAML string tables;
//   - 3D animation graphs, files named *.animgraph.yaml or *.animgraph.yml, parsed and validated by resource and anim3d, whose referenced glTF/GLB model must exist and load, whose clip names must exist in the model, whose bone masks must name bones in the model's skin (or node hierarchy when unskinned), and whose transition conditions must compile against declared parameters;
//   - voxel worlds, files named *.voxel.yaml or *.voxel.yml, parsed and validated by voxel.Parse, whose material files, named in materials relative to the world file, must exist and hold valid materials whose textures exist and decode;
//   - 3D world files named *.gridmap.yaml/.yml, *.terrain.yaml/.yml and *.foliage.yaml/.yml, parsed and validated by world3d, whose referenced mesh libraries (and their tile names for .gltf libraries), heightmaps, splat maps, layer textures, terrain definitions, foliage meshes, materials and density maps must exist and decode;
//   - Tiled maps (.tmj) and tilesets (.tsj), whose external tilesets must be JSON tilesets (.tsj or .json) that exist, whose tileset and image-layer images must exist, and which must load with tilemap.LoadTiled;
//   - LDtk projects (.ldtk), whose tileset images, level backgrounds and external level files (.ldtkl) must exist, and which must load with tilemap.LoadLDtkAllWith;
//   - sprite atlases, JSON files with top-level frames and meta objects as TexturePacker and Aseprite write them, whose meta.image must exist, whose frames must lie inside it, and which must load with sprite.LoadAtlas;
//   - liveops schedules, files named schedule.yaml, schedule.yml, *.schedule.yaml or *.schedule.yml, parsed and validated by pkg/online/liveops/schedule, rejecting unknown time zones, invalid wall-clock times, event windows whose end is not after start, and overlapping event IDs within or across schedule files in the same project;
//   - farming crops documents, files named *.crops.yaml or *.crops.yml and any other YAML file whose leading comment is the yaml-language-server modeline naming farming.CropsSchemaURL (as farming.EncodeCrops writes it), parsed and validated by farming.ParseCrops, rejecting, among others, a crop whose frames list does not have one frame per stage and crop IDs repeated within the file;
//   - wire schemas, files named *.wire.yaml or *.wire.yml, parsed and validated by pkg/online/netplay/wire, rejecting reserved, duplicate, out-of-range, or retired message IDs and overlapping module ID ranges within or across wire schema files in the same project;
//   - every other reference refs.Scan finds, which must name a file that exists, or a folder for game.yaml's asset inputs and installed packs that are folders: the scene a scene inherits or an object instances, references in scenes not named *.scene.yaml that a reference names as a scene, a material's texture, the paths game.yaml autoloads, builds assets from and installs packs into, and the rest; what a tool writes, such as an asset target's out, need not exist yet. game.yaml must parse, and so must the project indexes refs reads, with no uid shared by two files of one project.
//
// A reference to a file that is gone says where the file went when the project index (refs.IndexFileName) finds it again (refs.Project.Moved), and that game index updates the reference.
//
// A file a map or tileset names is resolved from that file's directory, as Tiled and LDtk write them. A scene's tilemap source, tileset file, chunks dir and material paths, and a YAML tileset's image, are resolved from its project root, the nearest directory above the scene that holds game.yaml, nsgo.yaml or go.mod, or the checked directory when none does. A scene names an atlas by name, as a sceneformat.AssetResolver resolves it: the name is the path of an atlas JSON file without its .json extension, either from the project root or as the file's base name, and when several atlases in the project match, the one nearest the scene, counting the directories up from the scene and down to the atlas, wins. A JSON file of that name that does not parse, or is not an atlas, is reported when a scene names it. PNG, JPEG and GIF images must also decode; other images only have to exist.
//
// Directories whose names start with "." or "_", and those named testdata, are skipped, as the go command skips them.
package assetcheck

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // decode GIF images' headers
	_ "image/jpeg" // decode JPEG images' headers
	_ "image/png"  // decode PNG images' headers
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/lfs"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

// Problem is one thing wrong with a file Check read.
type Problem struct {
	// File is the slash-separated path of the file at fault, relative to the checked directory.
	File string
	// Line is the 1-based line of the file that holds the problem, or 0 when the problem is about the whole file, such as a loader error that names no place in it.
	Line int
	// Column is the 1-based column on Line where the scene or YAML format knows it, or 0 when unknown.
	Column int
	// Object is the ID of the scene object the problem names or belongs to when known, or "" for file-wide or non-scene problems.
	Object string
	// Message says what is wrong.
	Message string
}

// Location formats p's source position as "file:line:column" when both Line and Column are known,
// "file:line" when only Line is known, or "file" otherwise.
func (p Problem) Location() string {
	if p.Line > 0 {
		if p.Column > 0 {
			return p.File + ":" + strconv.Itoa(p.Line) + ":" + strconv.Itoa(p.Column)
		}
		return p.File + ":" + strconv.Itoa(p.Line)
	}
	return p.File
}

// String formats p as "file:line: message", or "file: message" when it has no line, as compilers and go vet print theirs.
func (p Problem) String() string {
	if p.Line > 0 {
		return p.File + ":" + strconv.Itoa(p.Line) + ": " + p.Message
	}
	return p.File + ": " + p.Message
}

// Report is what Check found.
type Report struct {
	// Scenes, Maps, Tilesets and Atlases count the files of each kind that were checked: scene files, Tiled and LDtk maps, Tiled and YAML tilesets, and sprite atlases.
	Scenes, Maps, Tilesets, Atlases int
	// GridMaps, Terrains and Foliage count the 3D world YAML files that were checked: *.gridmap.yaml, *.terrain.yaml and *.foliage.yaml.
	GridMaps, Terrains, Foliage int
	// VoxelWorlds counts the voxel world files (*.voxel.yaml / *.voxel.yml) that were checked.
	VoxelWorlds int
	// Cutscenes counts the *.cutscene.yaml / *.cutscene.yml files that were checked.
	Cutscenes int
	// Screens counts the gameui *.screen.yaml / *.screen.yml files that were checked.
	Screens int
	// States counts the sprite animation state machine YAML files (*.states.yaml) that were checked.
	States int
	// AnimGraphs counts the 3D animation graph YAML files (*.animgraph.yaml / *.animgraph.yml) that were checked.
	AnimGraphs int
	// Sounds counts the sound YAML files (*.sound.yaml / *.sound.yml) that were checked.
	Sounds int
	// Music counts the adaptive music YAML files (*.music.yaml / *.music.yml) that were checked.
	Music int
	// Vars counts the flow variable declaration files (vars.yaml / *.vars.yaml) that were checked.
	Vars int
	// MapEvents counts the standalone map-event YAML files (*.event.yaml / *.event.yml) that were checked.
	MapEvents int
	// Tags counts the gameplay tag registry files (tags.yaml / *.tags.yaml or game.yaml tags.file) that were checked.
	Tags int
	// Cues counts the gameplay cue mapping files (cues.yaml / *.cues.yaml) that were checked.
	Cues int
	// Schedules counts the liveops schedule files (schedule.yaml / *.schedule.yaml) that were checked.
	Schedules int
	// Crops counts the farming crops documents (*.crops.yaml, or YAML naming the crops schema) that were checked.
	Crops int
	// WireSchemas counts the netplay wire schema files (*.wire.yaml / *.wire.yml) that were checked.
	WireSchemas int
	// Spawns counts the spawn schedule files (*.spawn.yaml / *.spawn.yml) that were checked.
	Spawns int
	// Dialogues counts the Yarn Spinner dialogue scripts (*.yarn) that were checked.
	Dialogues int
	// AssetManifests counts the localized asset manifest YAML files declared in game.yaml (l10n.assetManifests) that were checked.
	AssetManifests int
	// Connections counts the scene connections encountered in checked scenes.
	Connections int
	// Problems are the errors found, sorted by file, then line, then message.
	Problems []Problem
	// Warnings are non-fatal advisory issues (such as missing per-locale variants in localized asset manifests or localized text cut by overrun), sorted by file, then line, then message.
	Warnings []Problem
}

// OK reports whether Check found no problems.
func (r *Report) OK() bool { return len(r.Problems) == 0 }

// Options configures CheckWith.
type Options struct {
	// Components, when non-nil, are the game's component types, whose events and handlers a scene's connections name: every object's components are checked against them, as sceneformat.ParseWith checks them, and so is every connection, so a connection naming an event or handler its object does not declare, or a handler argument it does not take, is a Problem at the line that names it. In a scene that instances or inherits other scenes, the components its overrides write and every connection of the resolved scene are checked too, and an override that breaks a connection the other scenes bring is a Problem at the override; a fault a scene brings unchanged from another file is reported on that file only. Nil checks a connection's objects only, since the command line cannot know the types a game registers in Go.
	Components *sceneformat.ComponentRegistry
	// Custom, when non-nil, registers the game's custom screen widget builders by kind (ScreenBuildOptions.Custom), so CheckScreen flags any custom node whose kind is unregistered and measures custom widgets accurately.
	Custom map[string]func(gameui.ScreenNodeDoc) gameui.CustomWidget
}

// Check is CheckWith without Options: it checks that every connection names objects that exist, but not their events and handlers.
func Check(fsys fs.FS) (*Report, error) {
	return CheckWith(fsys, Options{})
}

// CheckWith walks fsys, such as os.DirFS of a game's directory, checks every scene, map, tileset and atlas in it as the package comment describes, and returns what it found. It returns an error only when fsys's root cannot be read; a file it cannot read or parse is a Problem.
func CheckWith(fsys fs.FS, opts Options) (*Report, error) {
	c := &checker{
		fsys:            fsys,
		components:      opts.Components,
		customWidgets:   opts.Custom,
		atlases:         make(map[string]*atlasInfo),
		checked:         make(map[string]bool),
		broken:          make(map[string]bool),
		images:          make(map[string]*imageInfo),
		materials:       make(map[string]bool),
		clips:           make(map[string]*clipCacheEntry),
		statesDocs:      make(map[string]*animclip.StateMachineDoc),
		soundDocs:       make(map[string]*resource.Sound),
		screenThemes:    make(map[string]*gameui.Theme),
		particles:       make(map[string]*particles.Config),
		particles3D:     make(map[string]particles3DCacheEntry),
		effects:         make(map[string]*particles.Effect),
		hdrs:            make(map[string]bool),
		luts:            make(map[string]bool),
		reflProbes:      make(map[string]bool),
		probeGrids:      make(map[string]bool),
		lightmaps:       make(map[string]bool),
		meshLibs:        make(map[string]*meshLibInfo),
		models:          make(map[string]*gltf.Document),
		tilesetDocs:     make(map[string]*tilemap.TilesetDoc),
		mapPhysics:      make(map[string]mapPhysicsLayers),
		roots:           make(map[string]string),
		sceneInfo:       make(map[string]*sceneCutsceneInfo),
		l10nByRoot:      make(map[string]*l10nIndex),
		varsByRoot:      make(map[string]*projectVars),
		tagsByRoot:      make(map[string]*projectTags),
		schedulesByRoot: make(map[string]*projectSchedules),
		subLevelFiles:   make(map[string]bool),
	}
	var scenes, cutscenes, screens, goFiles, nonTestGoFiles, statesFiles, animGraphFiles, animFiles, particleFiles, particle3DFiles, effectFiles, soundFiles, musicFiles, labelStyleFiles, soundBlendFiles, varsFiles, eventFiles, tagsFiles, cuesFiles, scheduleFiles, cropsFiles, wireFiles, spawnFiles, yarnFiles, gridMaps, terrains, foliages, voxelWorlds, lightmapFiles, tiledMaps, tilesets, yamlTilesets, ldtks, jsons, otherYAMLs, gameYAMLs []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == "." {
				return err
			}
			c.problem(p, 0, "%v", unwrapPathError(err))
			return nil
		}
		if d.IsDir() {
			if p != "." && project.SkipDir(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		name := strings.ToLower(d.Name())
		switch {
		case strings.HasSuffix(name, ".scene.yaml"), strings.HasSuffix(name, ".scene.yml"), strings.HasSuffix(name, ".layer.yaml"), strings.HasSuffix(name, ".layer.yml"):
			scenes = append(scenes, p)
		case strings.HasSuffix(name, ".tileset.yaml"), strings.HasSuffix(name, ".tileset.yml"):
			yamlTilesets = append(yamlTilesets, p)
		case strings.HasSuffix(name, ".cutscene.yaml"), strings.HasSuffix(name, ".cutscene.yml"):
			cutscenes = append(cutscenes, p)
		case strings.HasSuffix(name, ".screen.yaml"), strings.HasSuffix(name, ".screen.yml"):
			screens = append(screens, p)
		case strings.HasSuffix(name, ".states.yaml"), strings.HasSuffix(name, ".states.yml"):
			statesFiles = append(statesFiles, p)
		case strings.HasSuffix(name, ".animgraph.yaml"), strings.HasSuffix(name, ".animgraph.yml"):
			animGraphFiles = append(animGraphFiles, p)
		case strings.HasSuffix(name, ".animation.yaml"), strings.HasSuffix(name, ".animation.yml"):
			animFiles = append(animFiles, p)
		case strings.HasSuffix(name, ".particles.yaml"), strings.HasSuffix(name, ".particles.yml"):
			particleFiles = append(particleFiles, p)
		case strings.HasSuffix(name, ".particles3d.yaml"), strings.HasSuffix(name, ".particles3d.yml"):
			particle3DFiles = append(particle3DFiles, p)
		case strings.HasSuffix(name, ".effect.yaml"), strings.HasSuffix(name, ".effect.yml"):
			effectFiles = append(effectFiles, p)
		case strings.HasSuffix(name, ".sound.yaml"), strings.HasSuffix(name, ".sound.yml"):
			soundFiles = append(soundFiles, p)
		case strings.HasSuffix(name, ".music.yaml"), strings.HasSuffix(name, ".music.yml"):
			musicFiles = append(musicFiles, p)
		case strings.HasSuffix(name, ".labelstyle.yaml"), strings.HasSuffix(name, ".labelstyle.yml"):
			labelStyleFiles = append(labelStyleFiles, p)
		case strings.HasSuffix(name, ".soundblend.yaml"), strings.HasSuffix(name, ".soundblend.yml"):
			soundBlendFiles = append(soundBlendFiles, p)
		case name == "vars.yaml", name == "vars.yml", strings.HasSuffix(name, ".vars.yaml"), strings.HasSuffix(name, ".vars.yml"):
			varsFiles = append(varsFiles, p)
		case strings.HasSuffix(name, ".event.yaml"), strings.HasSuffix(name, ".event.yml"):
			eventFiles = append(eventFiles, p)
		case name == "tags.yaml", name == "tags.yml", strings.HasSuffix(name, ".tags.yaml"), strings.HasSuffix(name, ".tags.yml"):
			tagsFiles = append(tagsFiles, p)
		case name == "cues.yaml", name == "cues.yml", strings.HasSuffix(name, ".cues.yaml"), strings.HasSuffix(name, ".cues.yml"):
			cuesFiles = append(cuesFiles, p)
		case name == "schedule.yaml", name == "schedule.yml", strings.HasSuffix(name, ".schedule.yaml"), strings.HasSuffix(name, ".schedule.yml"):
			scheduleFiles = append(scheduleFiles, p)
		case strings.HasSuffix(name, ".crops.yaml"), strings.HasSuffix(name, ".crops.yml"):
			cropsFiles = append(cropsFiles, p)
		case strings.HasSuffix(name, ".wire.yaml"), strings.HasSuffix(name, ".wire.yml"):
			wireFiles = append(wireFiles, p)
		case strings.HasSuffix(name, ".spawn.yaml"), strings.HasSuffix(name, ".spawn.yml"):
			spawnFiles = append(spawnFiles, p)
		case strings.HasSuffix(name, ".yarn"):
			yarnFiles = append(yarnFiles, p)
		case strings.HasSuffix(name, ".gridmap.yaml"), strings.HasSuffix(name, ".gridmap.yml"):
			gridMaps = append(gridMaps, p)
		case strings.HasSuffix(name, ".terrain.yaml"), strings.HasSuffix(name, ".terrain.yml"):
			terrains = append(terrains, p)
		case strings.HasSuffix(name, ".voxel.yaml"), strings.HasSuffix(name, ".voxel.yml"):
			voxelWorlds = append(voxelWorlds, p)
		case strings.HasSuffix(name, ".foliage.yaml"), strings.HasSuffix(name, ".foliage.yml"):
			foliages = append(foliages, p)
		case strings.HasSuffix(name, ".lightmaps.yaml"), strings.HasSuffix(name, ".lightmaps.yml"):
			lightmapFiles = append(lightmapFiles, p)
		case strings.HasSuffix(name, ".tmj"):
			tiledMaps = append(tiledMaps, p)
		case strings.HasSuffix(name, ".tsj"):
			tilesets = append(tilesets, p)
		case strings.HasSuffix(name, ".ldtk"):
			ldtks = append(ldtks, p)
		case strings.HasSuffix(name, ".json"):
			jsons = append(jsons, p)
		case strings.HasSuffix(name, ".go"):
			goFiles = append(goFiles, p)
			if !strings.HasSuffix(name, "_test.go") {
				nonTestGoFiles = append(nonTestGoFiles, p)
			}
		case strings.HasSuffix(name, ".yaml"), strings.HasSuffix(name, ".yml"):
			if d.Name() == project.FileName {
				gameYAMLs = append(gameYAMLs, p)
			} else if d.Name() != project.NSGoFileName && d.Name() != refs.IndexFileName {
				otherYAMLs = append(otherYAMLs, p)
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("assetcheck: %w", err)
	}
	if c.refs, err = refs.ScanWith(fsys, refs.ScanOptions{Components: opts.Components}); err != nil {
		return nil, fmt.Errorf("assetcheck: %w", err)
	}
	// A prefab file shaped like a scene loads as one when an object instances it, so it is checked as a scene.
	for _, f := range c.refs.Files {
		if f.Kind == refs.KindPrefab && f.SceneShaped {
			scenes = append(scenes, f.Path)
		}
	}
	c.otherYAMLs = otherYAMLs

	// Atlases first, so that scenes and screens find their frames.
	for _, p := range jsons {
		c.sniffAtlas(p)
	}
	for _, p := range c.atlasPaths {
		c.checkAtlas(c.atlases[p])
	}
	c.checkAtlasVariants(gameYAMLs)
	for _, p := range tilesets {
		c.checkTiledTileset(p)
	}
	for _, p := range yamlTilesets {
		c.checkYAMLTileset(p)
	}
	for _, p := range tiledMaps {
		c.checkTiledMap(p)
	}
	for _, p := range ldtks {
		c.checkLDtk(p)
	}
	for _, p := range statesFiles {
		c.checkStates(p)
	}
	for _, p := range animGraphFiles {
		c.checkAnimGraph(p)
	}
	for _, p := range animFiles {
		c.checkClipFile(p)
	}
	for _, p := range soundFiles {
		c.checkSoundFile(p)
	}
	for _, p := range musicFiles {
		c.checkMusicFile(p)
	}
	for _, p := range labelStyleFiles {
		c.checkLabelStyleFile(p)
	}
	for _, p := range soundBlendFiles {
		c.checkSoundBlendFile(p)
	}
	for _, p := range varsFiles {
		c.checkVars(p)
	}
	for _, p := range eventFiles {
		c.checkMapEventFile(p)
	}
	c.collectSubLevelFiles(scenes)
	for _, p := range scenes {
		c.checkScene(p)
	}
	for _, p := range lightmapFiles {
		c.checkLightmapSidecar(p, nil)
	}
	for _, p := range cutscenes {
		c.checkCutscene(p)
	}
	if len(otherYAMLs) > 0 {
		c.loadLocaleTables(otherYAMLs)
	}
	c.checkL10nCodeAndSceneKeys(nonTestGoFiles, scenes)
	if len(gameYAMLs) > 0 {
		c.checkFonts(gameYAMLs)
		c.checkL10nAssetManifests(gameYAMLs)
	}
	for _, p := range screens {
		c.checkScreen(p)
	}
	for _, p := range goFiles {
		c.checkGeneratedScreen(p)
	}
	for _, p := range gridMaps {
		c.checkGridMap(p)
	}
	for _, p := range terrains {
		c.checkTerrain(p)
	}
	for _, p := range foliages {
		c.checkFoliage(p)
	}
	for _, p := range voxelWorlds {
		c.checkVoxelWorld(p)
	}
	c.checkCuesFiles(cuesFiles, otherYAMLs)
	c.checkTags(tagsFiles, gameYAMLs, append(slices.Clone(otherYAMLs), cuesFiles...), scenes)
	for _, p := range scheduleFiles {
		c.checkSchedule(p)
	}
	c.checkCropsFiles(cropsFiles, otherYAMLs)
	if len(wireFiles) > 0 {
		c.checkWireFiles(wireFiles)
	}
	for _, p := range spawnFiles {
		c.checkSpawnFile(p)
	}
	for _, p := range yarnFiles {
		c.checkYarn(p)
	}
	for _, p := range particleFiles {
		if _, ok := c.particles[p]; !ok && !c.checked[p] {
			c.loadParticles(p)
		}
	}
	for _, p := range particle3DFiles {
		if _, ok := c.particles3D[p]; !ok && !c.checked[p] {
			c.checkParticles3DFile(p)
		}
	}
	for _, p := range effectFiles {
		if _, ok := c.effects[p]; !ok && !c.checked[p] {
			c.loadEffect(p)
		}
	}
	c.checkRefs()
	return c.finish(), nil
}

// checker holds what one Check has read so far.
type checker struct {
	fsys   fs.FS
	report Report
	// atlasPaths are the atlas files found, in walk order, and atlases describes each.
	atlasPaths []string
	atlases    map[string]*atlasInfo
	// nonAtlases are the other JSON files found, in walk order, which matter only when a scene names one as an atlas.
	nonAtlases []nonAtlas
	// checked marks the map and tileset files already checked, which a reference to them does not check again.
	checked map[string]bool
	// broken marks the files with a problem, whose loaders are not run again to report the same fault in other words.
	broken map[string]bool
	// images caches what each referenced image turned out to be.
	images map[string]*imageInfo
	// materials marks the material files already checked.
	materials map[string]bool
	// clips caches each animation clip file checked (clip is nil when invalid).
	clips map[string]*clipCacheEntry
	// statesDocs caches parsed *.states.yaml files (nil when invalid).
	statesDocs map[string]*animclip.StateMachineDoc
	// soundDocs caches parsed *.sound.yaml resource files (nil when invalid).
	soundDocs map[string]*resource.Sound
	// screenThemes caches each theme file a screen names, applied over the screen default theme (nil when invalid).
	screenThemes map[string]*gameui.Theme
	// particles caches each particle emitter file checked, nil for one that did not parse.
	particles map[string]*particles.Config
	// particles3D caches each 3D particle emitter file checked and any parse error it returned.
	particles3D map[string]particles3DCacheEntry
	// effects caches each particle effect file checked, nil for one that did not parse.
	effects map[string]*particles.Effect
	// hdrs marks the Radiance HDR sky files already checked.
	hdrs map[string]bool
	// luts marks the color lookup table files already checked.
	luts map[string]bool
	// reflProbes marks the baked reflection probe HDR cubemap files already checked.
	reflProbes map[string]bool
	// probeGrids marks the baked light probe grid YAML files already checked.
	probeGrids map[string]bool
	// lightmaps marks the baked lightmap sidecar YAML files already checked.
	lightmaps map[string]bool
	// meshLibs caches parsed glTF 2.0 mesh libraries referenced by *.gridmap.yaml files.
	meshLibs map[string]*meshLibInfo
	// models holds each glTF model loaded so far, nil for one that does not load.
	models map[string]*gltf.Document
	// tilesetDocs caches each YAML tileset checked, nil for one that does not parse.
	tilesetDocs map[string]*tilemap.TilesetDoc
	// mapPhysics caches the physics layers of the tilesets of each map and YAML tileset that checkTilePhysicsLayers has read, keyed by path and LDtk level.
	mapPhysics map[string]mapPhysicsLayers
	// roots caches the project root of each directory.
	roots map[string]string
	// refs is what refs.Scan found: every reference between the files, and the project indexes that say where a moved file went.
	refs *refs.Project
	// components are Options.Components.
	components *sceneformat.ComponentRegistry
	// customWidgets are Options.Custom.
	customWidgets map[string]func(gameui.ScreenNodeDoc) gameui.CustomWidget
	// otherYAMLs are YAML files that may hold l10n string tables, lazily indexed per project root when cutscenes check dialogue line IDs.
	otherYAMLs []string
	// sceneInfo caches the resolved version, 2D/3D kind and object metadata of scenes referenced by cutscenes.
	sceneInfo map[string]*sceneCutsceneInfo
	// l10nByRoot caches discovered l10n string table keys per project root.
	l10nByRoot map[string]*l10nIndex
	// actionsByRoot caches declared input actions from game.yaml per project root.
	actionsByRoot map[string]map[string]bool
	// audioByRoot caches declared audio concurrency groups from game.yaml per project root.
	audioByRoot map[string]*soundProjectAudio
	// visLayersByRoot caches declared visibility layer tables from game.yaml per project root.
	visLayersByRoot map[string]*sceneformat.VisibilityLayerTable
	// physLayersByRoot caches declared physics layer tables from game.yaml per project root.
	physLayersByRoot map[string]*sceneformat.PhysicsLayerTable
	// varsByRoot caches declared flow variables per project root for validating dialogue scripts.
	varsByRoot map[string]*projectVars
	// tagsByRoot caches declared gameplay tag registries per project root for validating tags across YAML formats.
	tagsByRoot map[string]*projectTags
	// schedulesByRoot caches declared schedule event IDs per project root to catch overlapping event IDs across files.
	schedulesByRoot map[string]*projectSchedules
	// localeTables holds the parsed l10n YAML string tables discovered in each project root.
	localeTables map[string]*projectLocales
	// subLevelFiles marks scene files referenced as external World Layer / Sub-Level files (dataLayers[*].file) by another scene.
	subLevelFiles map[string]bool
	// curObjectFile and curObject tag scene-object problems recorded against curObjectFile with Object.
	curObjectFile string
	curObject     string
}

// withObject scopes problems recorded against file inside fn to objectID.
func (c *checker) withObject(file, objectID string, fn func()) {
	prevFile, prevObj := c.curObjectFile, c.curObject
	c.curObjectFile, c.curObject = file, objectID
	defer func() {
		c.curObjectFile, c.curObject = prevFile, prevObj
	}()
	fn()
}

// problem records a problem in file at line (0 for none).
func (c *checker) problem(file string, line int, format string, args ...any) {
	c.problemAt(file, line, 0, format, args...)
}

// problemAt records a problem in file at 1-based line and column (0 for unknown).
func (c *checker) problemAt(file string, line, col int, format string, args ...any) {
	obj := ""
	if file == c.curObjectFile {
		obj = c.curObject
	}
	c.problemOnObject(file, line, col, obj, format, args...)
}

// problemOnObject records a problem in file at 1-based line and column attributed to objectID (or "" for none).
func (c *checker) problemOnObject(file string, line, col int, objectID, format string, args ...any) {
	c.broken[file] = true
	if line <= 0 {
		col = 0
	}
	c.report.Problems = append(c.report.Problems, Problem{File: file, Line: line, Column: col, Object: objectID, Message: fmt.Sprintf(format, args...)})
}

// warning records a non-fatal advisory warning in file at line (0 for none).
func (c *checker) warning(file string, line int, format string, args ...any) {
	if line < 0 {
		line = 0
	}
	c.report.Warnings = append(c.report.Warnings, Problem{File: file, Line: line, Message: fmt.Sprintf(format, args...)})
}

// finish sorts the problems and warnings, drops repeats and returns the report.
func (c *checker) finish() *Report {
	r := &c.report
	cmpProblem := func(a, b Problem) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column), cmp.Compare(a.Object, b.Object), cmp.Compare(a.Message, b.Message))
	}
	slices.SortFunc(r.Problems, cmpProblem)
	r.Problems = slices.Compact(r.Problems)
	slices.SortFunc(r.Warnings, cmpProblem)
	r.Warnings = slices.Compact(r.Warnings)
	return r
}

// readFile reads p, recording a problem and returning false when it cannot.
func (c *checker) readFile(p string) ([]byte, bool) {
	data, err := fs.ReadFile(c.fsys, p)
	if err != nil {
		c.problem(p, 0, "%v", unwrapPathError(err))
		return nil, false
	}
	return data, true
}

// unwrapPathError drops the operation and path an fs.PathError adds, which the problem's file already says.
func unwrapPathError(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}

// resolve joins ref, a path written in a file, to dir, the directory it is relative to, and returns the slash-separated path in the checked directory, or an error saying why ref cannot name a file there: project.ResolveRef, the rule project.Resolver reads an atlas's meta.image by too.
func resolve(dir, ref string) (string, error) {
	return project.ResolveRef(dir, ref)
}

// hasScheme reports whether ref starts with a URI scheme of two or more letters, such as asset: or https: (project.HasScheme).
func hasScheme(ref string) bool {
	return project.HasScheme(ref)
}

// errNotFound is why a referenced file that does not exist cannot be read.
var errNotFound = errors.New("not found")

// fileMissing returns why p cannot be read as a file, or nil when it can.
func (c *checker) fileMissing(p string) error {
	info, err := fs.Stat(c.fsys, p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errNotFound
	case err != nil:
		return unwrapPathError(err)
	case info.IsDir():
		return errors.New("is a directory")
	}
	return nil
}

// fileRef checks that ref, written at line of file and relative to dir, names a file that exists. what describes the reference in messages, such as "external tileset". It returns the resolved path and whether it is usable.
func (c *checker) fileRef(file string, line int, dir, ref, what string) (string, bool) {
	p, err := resolve(dir, ref)
	if err != nil {
		c.problem(file, line, "%s %v", what, err)
		return "", false
	}
	if err := c.fileMissing(p); err != nil {
		c.problem(file, line, "%s %q: %v%s", what, ref, err, c.movedHint(dir, p, err))
		return "", false
	}
	return p, true
}

// imageInfo is what a referenced image file turned out to be.
type imageInfo struct {
	// err is why the image cannot be used, or nil.
	err error
	// width and height are the image's size in pixels, when it decoded.
	width, height int
	sized         bool
}

// imageRef checks that ref, written at line of file and relative to dir, names an image that exists and, for the formats the standard library decodes, decodes. It returns the image, or nil after recording a problem.
func (c *checker) imageRef(file string, line int, dir, ref, what string) *imageInfo {
	p, err := resolve(dir, ref)
	if err != nil {
		c.problem(file, line, "%s %v", what, err)
		return nil
	}
	img := c.image(p)
	if img.err != nil {
		c.problem(file, line, "%s %q: %v%s", what, ref, img.err, c.movedHint(dir, p, img.err))
		return nil
	}
	return img
}

// lfsPointerPrefix returns the first lfs.PointerPrefixSize bytes of the file at p, or nil when it cannot be read, which the load that follows reports in its own terms.
func (c *checker) lfsPointerPrefix(p string) []byte {
	f, err := c.fsys.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	prefix, err := io.ReadAll(io.LimitReader(f, lfs.PointerPrefixSize))
	if err != nil {
		return nil
	}
	return prefix
}

// image reads the image at p once and returns what it is. Only a small prefix is read into memory: enough to recognize a Git LFS pointer, whose file is small, while the rest streams into image.DecodeConfig, so a check's I/O and memory follow the headers rather than the total image bytes.
func (c *checker) image(p string) *imageInfo {
	if img, ok := c.images[p]; ok {
		return img
	}
	img := &imageInfo{}
	c.images[p] = img
	if img.err = c.fileMissing(p); img.err != nil {
		return img
	}
	switch strings.ToLower(path.Ext(p)) {
	case ".png", ".jpg", ".jpeg", ".gif":
	case ".ktx2":
		data, err := fs.ReadFile(c.fsys, p)
		if err != nil {
			img.err = unwrapPathError(err)
			return img
		}
		h, _, err := ktx2.DecodeHeader(data)
		if err != nil {
			img.err = fmt.Errorf("does not decode: %w", err)
			return img
		}
		if h.KVDByteLength > 0 {
			end := uint64(h.KVDByteOffset) + uint64(h.KVDByteLength)
			if end > uint64(len(data)) {
				img.err = errors.New("does not decode: KTX2 key/value data out of bounds")
				return img
			}
			kvd, err := ktx2.DecodeKVD(data[h.KVDByteOffset:end])
			if err != nil {
				img.err = fmt.Errorf("does not decode: %w", err)
				return img
			}
			if v, ok := kvd[importsettings.FilterKey]; ok && string(v) != "linear" && string(v) != "nearest" {
				img.err = fmt.Errorf("does not decode: KTX2 %s %q must be linear or nearest", importsettings.FilterKey, v)
				return img
			}
		}
		img.width, img.height, img.sized = int(h.PixelWidth), int(h.PixelHeight), true
		return img
	default:
		return img
	}
	f, err := c.fsys.Open(p)
	if err != nil {
		img.err = unwrapPathError(err)
		return img
	}
	defer f.Close()
	prefix, err := io.ReadAll(io.LimitReader(f, lfs.PointerPrefixSize))
	if err != nil {
		img.err = unwrapPathError(err)
		return img
	}
	// A Git LFS pointer is not a broken image: its content was not fetched, and the fix names the command that fetches it.
	if err := lfs.ContentError(prefix); err != nil {
		img.err = err
		return img
	}
	cfg, _, err := image.DecodeConfig(io.MultiReader(bytes.NewReader(prefix), f))
	if err != nil {
		img.err = fmt.Errorf("does not decode: %w", err)
		return img
	}
	img.width, img.height, img.sized = cfg.Width, cfg.Height, true
	return img
}

// projectRoot returns the project root of the files in dir: the nearest directory at or above it that holds game.yaml, nsgo.yaml or go.mod, or "." when none does, as refs.Project.Root finds it.
func (c *checker) projectRoot(dir string) string {
	if r, ok := c.roots[dir]; ok {
		return r
	}
	root := "."
	if dir != "." {
		if c.fileMissing(path.Join(dir, project.FileName)) == nil || c.fileMissing(path.Join(dir, project.NSGoFileName)) == nil || c.fileMissing(path.Join(dir, "go.mod")) == nil {
			root = dir
		} else {
			root = c.projectRoot(path.Dir(dir))
		}
	}
	c.roots[dir] = root
	return root
}

// movedHint returns, for a reference written relative to dir to the file p that could not be read because of err, where the project index says the file went, as "; it moved to ..." in the reference's own form, or "" when err is not that the file is gone or the index does not know where it went.
func (c *checker) movedHint(dir, p string, err error) string {
	if !errors.Is(err, errNotFound) || c.refs == nil {
		return ""
	}
	to, ok := c.refs.Moved(p)
	if !ok {
		return ""
	}
	return fmt.Sprintf("; it moved to %q; run game index to update the reference", refs.RelPath(dir, to))
}

// checkRefs reports what refs.Scan found wrong, a game.yaml or an index that does not parse or a shared uid, and checks every reference refs.Scan found that the rest of the check did not already report at its file and line: what it names must exist, as a folder when the reference names one, unless a tool writes it.
func (c *checker) checkRefs() {
	type fileLine struct {
		file string
		line int
	}
	reported := make(map[fileLine]bool, len(c.report.Problems))
	for _, p := range c.report.Problems {
		reported[fileLine{p.File, p.Line}] = true
	}
	for _, p := range c.refs.Problems {
		c.problem(p.File, p.Line, "%s", p.Message)
	}
	for _, r := range c.refs.Refs {
		if r.Target == "" || r.Output || reported[fileLine{r.File, r.Line}] {
			continue
		}
		missing := c.fileMissing
		if r.Dir {
			missing = c.dirMissing
		}
		if err := missing(r.Target); err != nil {
			hint := ""
			if h := c.refs.MovedHint(r); h != "" && errors.Is(err, errNotFound) {
				hint = "; " + h
			}
			c.problem(r.File, r.Line, "%s %q: %v%s", r.Field, r.Value, err, hint)
			continue
		}
		// A buffer or image file a .gltf names is an input the model loader reads, so a pointer there reports the content the model needs, at the line that names it.
		if r.Field == refs.FieldModelBuffer || r.Field == refs.FieldModelImage {
			if err := lfs.ContentError(c.lfsPointerPrefix(r.Target)); err != nil {
				c.problem(r.File, r.Line, "%s %q: %v", r.Field, r.Value, err)
			}
		}
	}
}

// dirMissing returns why p cannot be read as a folder, or nil when it can.
func (c *checker) dirMissing(p string) error {
	info, err := fs.Stat(c.fsys, p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errNotFound
	case err != nil:
		return unwrapPathError(err)
	case !info.IsDir():
		return errors.New("is not a directory")
	}
	return nil
}

// plural returns "n one" when n is 1 and "n many" otherwise.
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// Summary returns a line counting the files checked and the problems found, such as "1 scene, 2 maps, 0 tilesets, 1 atlas: 3 problems".
func (r *Report) Summary() string {
	counts := plural(r.Scenes, "scene", "scenes") + ", " + plural(r.Maps, "map", "maps") + ", " + plural(r.Tilesets, "tileset", "tilesets") + ", " + plural(r.Atlases, "atlas", "atlases")
	if r.GridMaps > 0 {
		counts += ", " + plural(r.GridMaps, "grid map", "grid maps")
	}
	if r.Terrains > 0 {
		counts += ", " + plural(r.Terrains, "terrain", "terrains")
	}
	if r.Foliage > 0 {
		counts += ", " + plural(r.Foliage, "foliage file", "foliage files")
	}
	if r.VoxelWorlds > 0 {
		counts += ", " + plural(r.VoxelWorlds, "voxel world", "voxel worlds")
	}
	if r.Cutscenes > 0 {
		counts += ", " + plural(r.Cutscenes, "cutscene", "cutscenes")
	}
	if r.Screens > 0 {
		counts += ", " + plural(r.Screens, "screen", "screens")
	}
	if r.States > 0 {
		counts += ", " + plural(r.States, "state machine", "state machines")
	}
	if r.AnimGraphs > 0 {
		counts += ", " + plural(r.AnimGraphs, "anim graph", "anim graphs")
	}
	if r.Vars > 0 {
		counts += ", " + plural(r.Vars, "vars file", "vars files")
	}
	if r.Tags > 0 {
		counts += ", " + plural(r.Tags, "tag registry", "tag registries")
	}
	if r.Cues > 0 {
		counts += ", " + plural(r.Cues, "cue file", "cue files")
	}
	if r.Schedules > 0 {
		counts += ", " + plural(r.Schedules, "schedule", "schedules")
	}
	if r.Crops > 0 {
		counts += ", " + plural(r.Crops, "crops file", "crops files")
	}
	if r.WireSchemas > 0 {
		counts += ", " + plural(r.WireSchemas, "wire schema", "wire schemas")
	}
	if r.Spawns > 0 {
		counts += ", " + plural(r.Spawns, "spawn schedule", "spawn schedules")
	}
	if r.Dialogues > 0 {
		counts += ", " + plural(r.Dialogues, "dialogue", "dialogues")
	}
	if r.Music > 0 {
		counts += ", " + plural(r.Music, "music file", "music files")
	}
	if r.AssetManifests > 0 {
		counts += ", " + plural(r.AssetManifests, "asset manifest", "asset manifests")
	}
	var status string
	if r.OK() {
		status = counts + ": no problems"
	} else {
		status = counts + ": " + plural(len(r.Problems), "problem", "problems")
	}
	if len(r.Warnings) > 0 {
		status += ", " + plural(len(r.Warnings), "warning", "warnings")
	}
	return status
}
