package sceneformat_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestDependenciesDirectAndDeterministic(t *testing.T) {
	src := `version: 4
name: Kitchen Sink
environment:
  sky:
    kind: hdr
    hdr: env/noon.hdr
layers:
  - name: world
    objects:
      - id: hero
        sprite: {atlas: sprites/hero, frame: idle}
        material: materials/gloss.material.yaml
        particles: {file: fx/sparks.particles.yaml, atlas: sprites/fx}
        sound: {sound: sfx/step.wav}
      - id: hero_copy
        sprite: {atlas: sprites/hero, frame: run}
        sound: {sound: sfx/step.wav}
      - id: crate
        model: models/crate.glb
        decal: {texture: decals/scuff.png, normal: decals/scuff_n.png}
      - id: fox
        mesh: sphere
        fur:
          count: 10
          length: 0.1
          densityMap: {image: textures/fox_density.png}
          lengthMap: {image: textures/fox_length.png, channel: g}
      - id: sign
        sprite3d: {texture: ui/sign.png}
      - id: probe
        reflectionProbe:
          size: [4, 4, 4]
          cubemap: probes/room.hdr
      - id: rig
        components:
          skeletal:
            rig: rigs/hero.skel.yaml
            atlas: sprites/rig
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	want := []sceneformat.Dependency{
		{Kind: sceneformat.DependencyAtlas, Path: "sprites/fx"},
		{Kind: sceneformat.DependencyAtlas, Path: "sprites/hero"},
		{Kind: sceneformat.DependencyAtlas, Path: "sprites/rig"},
		{Kind: sceneformat.DependencyImage, Path: "decals/scuff.png"},
		{Kind: sceneformat.DependencyImage, Path: "decals/scuff_n.png"},
		{Kind: sceneformat.DependencyImage, Path: "env/noon.hdr"},
		{Kind: sceneformat.DependencyImage, Path: "probes/room.hdr"},
		{Kind: sceneformat.DependencyImage, Path: "textures/fox_density.png"},
		{Kind: sceneformat.DependencyImage, Path: "textures/fox_length.png"},
		{Kind: sceneformat.DependencyImage, Path: "ui/sign.png"},
		{Kind: sceneformat.DependencyMaterial, Path: "materials/gloss.material.yaml"},
		{Kind: sceneformat.DependencyModel, Path: "models/crate.glb"},
		{Kind: sceneformat.DependencyParticles, Path: "fx/sparks.particles.yaml"},
		{Kind: sceneformat.DependencySkeleton, Path: "rigs/hero.skel.yaml"},
		{Kind: sceneformat.DependencySound, Path: "sfx/step.wav"},
	}

	first, err := sceneformat.Dependencies(doc, nil)
	if err != nil {
		t.Fatalf("Dependencies: %v", err)
	}
	if !slices.Equal(first, want) {
		t.Fatalf("Dependencies =\n%v\nwant\n%v", first, want)
	}

	// Deterministic across repeated runs.
	for range 5 {
		again, err := sceneformat.Dependencies(doc, nil)
		if err != nil {
			t.Fatalf("Dependencies repeat: %v", err)
		}
		if !slices.Equal(again, first) {
			t.Fatalf("non-deterministic output:\n%v\nvs\n%v", again, first)
		}
	}
}

func TestDependenciesInstancedScenes(t *testing.T) {
	fsys := fstest.MapFS{
		"prefabs/gun.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: main
    objects:
      - id: barrel
        sprite: {atlas: weapons, frame: rifle}
        sound: {sound: sfx/shot.wav}
`)},
		"prefabs/enemy.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: main
    objects:
      - id: body
        sprite: {atlas: enemy, frame: idle}
        material: materials/armor.material.yaml
      - id: weapon
        scene: prefabs/gun.scene.yaml
`)},
	}

	rootSrc := `version: 2
layers:
  - name: actors
    objects:
      - id: e1
        scene: prefabs/enemy.scene.yaml
      - id: e2
        scene: prefabs/enemy.scene.yaml
        overrides:
          body:
            sprite: {atlas: boss, frame: idle}
`
	doc, err := sceneformat.Parse([]byte(rootSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	got, err := sceneformat.Dependencies(doc, sceneformat.FSScenes{FS: fsys})
	if err != nil {
		t.Fatalf("Dependencies: %v", err)
	}
	want := []sceneformat.Dependency{
		{Kind: sceneformat.DependencyAtlas, Path: "boss"},
		{Kind: sceneformat.DependencyAtlas, Path: "enemy"},
		{Kind: sceneformat.DependencyAtlas, Path: "weapons"},
		{Kind: sceneformat.DependencyMaterial, Path: "materials/armor.material.yaml"},
		{Kind: sceneformat.DependencyScene, Path: "prefabs/enemy.scene.yaml"},
		{Kind: sceneformat.DependencyScene, Path: "prefabs/gun.scene.yaml"},
		{Kind: sceneformat.DependencySound, Path: "sfx/shot.wav"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Dependencies =\n%v\nwant\n%v", got, want)
	}
}

func TestDependenciesInheritedSceneAndOverrides(t *testing.T) {
	fsys := fstest.MapFS{
		"scenes/base.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: ground
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 2
      height: 1
      tileset: base_tiles
      data: [1, 1]
    objects:
      - id: hero
        sprite: {atlas: base_hero, frame: idle}
        material: materials/base.material.yaml
`)},
	}

	childSrc := `version: 2
inherits: scenes/base.scene.yaml
layerOverrides:
  ground:
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 2
      height: 1
      tileset: ice_tiles
      data: [1, 1]
overrides:
  hero:
    sprite: {atlas: snow_hero, frame: idle}
layers:
  - name: ground
    objects:
      - id: flare
        particles: {file: fx/snow.particles.yaml}
`
	doc, err := sceneformat.Parse([]byte(childSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	got, err := sceneformat.Dependencies(doc, sceneformat.FSScenes{FS: fsys})
	if err != nil {
		t.Fatalf("Dependencies: %v", err)
	}
	// Overridden base_hero and base_tiles are replaced in the resolved scene,
	// while base.scene.yaml and inherited materials/base.material.yaml remain.
	want := []sceneformat.Dependency{
		{Kind: sceneformat.DependencyAtlas, Path: "ice_tiles"},
		{Kind: sceneformat.DependencyAtlas, Path: "snow_hero"},
		{Kind: sceneformat.DependencyMaterial, Path: "materials/base.material.yaml"},
		{Kind: sceneformat.DependencyParticles, Path: "fx/snow.particles.yaml"},
		{Kind: sceneformat.DependencyScene, Path: "scenes/base.scene.yaml"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Dependencies =\n%v\nwant\n%v", got, want)
	}
}

func TestDependenciesTilemapBackedScenes(t *testing.T) {
	const tilesetYAML = `version: 1
tileWidth: 16
tileHeight: 16
image: tiles/cave.png
columns: 4
tileCount: 8
`
	const tiledTSJ = `{
  "name": "dungeon",
  "tilewidth": 16,
  "tileheight": 16,
  "tilecount": 4,
  "columns": 2,
  "image": "../tiles/dungeon.png",
  "imagewidth": 32,
  "imageheight": 32
}`
	const tiledTMJ = `{
  "width": 2,
  "height": 2,
  "tilewidth": 16,
  "tileheight": 16,
  "tilesets": [{"firstgid": 1, "source": "dungeon.tsj"}],
  "layers": [{"name": "floor", "type": "tilelayer", "width": 2, "height": 2, "data": [1, 2, 3, 4], "visible": true, "opacity": 1}]
}`
	const materialYAML = `version: 1
type: material
texture: textures/stone.png
normalMap:
  texture: textures/stone_n.png
clearcoat: 1
clearcoatMap:
  texture: textures/stone_cc.png
sheen:
  colorMap:
    texture: textures/stone_sheen.png
shading: toon
toon:
  ramp: textures/stone_ramp.png
  faceShadow:
    texture: textures/stone_face.png
`
	fsys := fstest.MapFS{
		"tiles/cave.tileset.yaml":       &fstest.MapFile{Data: []byte(tilesetYAML)},
		"maps/dungeon.tsj":              &fstest.MapFile{Data: []byte(tiledTSJ)},
		"maps/level1.tmj":               &fstest.MapFile{Data: []byte(tiledTMJ)},
		"materials/stone.material.yaml": &fstest.MapFile{Data: []byte(materialYAML)},
	}

	sceneSrc := `version: 2
tilemaps:
  shared_cave:
    tileWidth: 16
    tileHeight: 16
    width: 2
    height: 1
    tilesetFile: tiles/cave.tileset.yaml
    tileLayers:
      - name: main
        rows: ["0 1"]
layers:
  - name: cave
    tilemap:
      ref: shared_cave
  - name: dungeon
    tilemap:
      source: maps/level1.tmj
    objects:
      - id: wall
        material: materials/stone.material.yaml
`
	doc, err := sceneformat.Parse([]byte(sceneSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	// With a plain SceneResolver (no FileResolver), direct tilemap/tileset/material deps are returned.
	gotShallow, err := sceneformat.Dependencies(doc, sceneformat.FSScenes{FS: fsys})
	if err != nil {
		t.Fatalf("Dependencies (FSScenes): %v", err)
	}
	wantShallow := []sceneformat.Dependency{
		{Kind: sceneformat.DependencyMaterial, Path: "materials/stone.material.yaml"},
		{Kind: sceneformat.DependencyTilemap, Path: "maps/level1.tmj"},
		{Kind: sceneformat.DependencyTileset, Path: "tiles/cave.tileset.yaml"},
	}
	if !slices.Equal(gotShallow, wantShallow) {
		t.Fatalf("Dependencies (FSScenes) =\n%v\nwant\n%v", gotShallow, wantShallow)
	}

	// With FSAssets (implements FileResolver), transitive tilesets and images are discovered too.
	gotDeep, err := sceneformat.Dependencies(doc, sceneformat.FSAssets{FS: fsys})
	if err != nil {
		t.Fatalf("Dependencies (FSAssets): %v", err)
	}
	wantDeep := []sceneformat.Dependency{
		{Kind: sceneformat.DependencyImage, Path: "textures/stone.png"},
		{Kind: sceneformat.DependencyImage, Path: "textures/stone_cc.png"},
		{Kind: sceneformat.DependencyImage, Path: "textures/stone_face.png"},
		{Kind: sceneformat.DependencyImage, Path: "textures/stone_n.png"},
		{Kind: sceneformat.DependencyImage, Path: "textures/stone_ramp.png"},
		{Kind: sceneformat.DependencyImage, Path: "textures/stone_sheen.png"},
		{Kind: sceneformat.DependencyImage, Path: "tiles/cave.png"},
		{Kind: sceneformat.DependencyImage, Path: "tiles/dungeon.png"},
		{Kind: sceneformat.DependencyMaterial, Path: "materials/stone.material.yaml"},
		{Kind: sceneformat.DependencyTilemap, Path: "maps/level1.tmj"},
		{Kind: sceneformat.DependencyTileset, Path: "maps/dungeon.tsj"},
		{Kind: sceneformat.DependencyTileset, Path: "tiles/cave.tileset.yaml"},
	}
	if !slices.Equal(gotDeep, wantDeep) {
		t.Fatalf("Dependencies (FSAssets) =\n%v\nwant\n%v", gotDeep, wantDeep)
	}
}

func TestDependenciesErrors(t *testing.T) {
	if _, err := sceneformat.Dependencies(nil, nil); err == nil {
		t.Fatal("Dependencies(nil) succeeded, want error")
	}

	// Missing instanced scene returns error.
	doc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: actors
    objects:
      - id: e1
        scene: prefabs/missing.scene.yaml
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := sceneformat.Dependencies(doc, sceneformat.FSScenes{FS: fstest.MapFS{}}); err == nil || !strings.Contains(err.Error(), "prefabs/missing.scene.yaml") {
		t.Fatalf("Dependencies missing scene err = %v, want path mention", err)
	}

	// Cycle returns error.
	cycleFS := fstest.MapFS{
		"a.scene.yaml": &fstest.MapFile{Data: []byte("version: 2\ninherits: b.scene.yaml\n")},
		"b.scene.yaml": &fstest.MapFile{Data: []byte("version: 2\ninherits: a.scene.yaml\n")},
	}
	docA, err := sceneformat.FSScenes{FS: cycleFS}.Scene("a.scene.yaml")
	if err != nil {
		t.Fatalf("Scene(a): %v", err)
	}
	if _, err := sceneformat.Dependencies(docA, sceneformat.FSScenes{FS: cycleFS}); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("Dependencies cycle err = %v, want cycle error", err)
	}

	// Path traversal inside Tiled map returns error.
	traversalFS := fstest.MapFS{
		"maps/bad.tmj": &fstest.MapFile{Data: []byte(`{
  "width": 1,
  "height": 1,
  "tilewidth": 16,
  "tileheight": 16,
  "tilesets": [{"firstgid": 1, "source": "../../escape.tsj"}],
  "layers": [{"name": "floor", "type": "tilelayer", "width": 1, "height": 1, "data": [1], "visible": true, "opacity": 1}]
}`)},
	}
	traversalDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    tilemap:
      source: maps/bad.tmj
`))
	if err != nil {
		t.Fatalf("Parse traversal scene: %v", err)
	}
	if _, err := sceneformat.Dependencies(traversalDoc, sceneformat.FSAssets{FS: traversalFS}); err == nil || !strings.Contains(err.Error(), "outside project root") {
		t.Fatalf("Dependencies path traversal err = %v, want outside project root error", err)
	}
}

func TestDependenciesIncludesCSGMesh(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: csg_root
        csg: {op: union}
        children:
          - id: piece
            csg: {shape: mesh, mesh: models/rock.glb}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	deps, err := sceneformat.Dependencies(doc, nil)
	if err != nil {
		t.Fatalf("Dependencies: %v", err)
	}
	want := []sceneformat.Dependency{{Kind: sceneformat.DependencyModel, Path: "models/rock.glb"}}
	if !slices.Equal(deps, want) {
		t.Fatalf("Dependencies = %+v, want %+v", deps, want)
	}
}

func TestDependenciesParticles3DAndEffects(t *testing.T) {
	const effectYAML = `version: 1
emitters:
  - config:
      rate: 10
      lifetimeMin: 100ms
      lifetimeMax: 200ms
  - file: fx/sparks.particles.yaml
emitters3d:
  - file: fx/embers.particles3d.yaml
`
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: embers
        particles3d: {file: fx/torch.particles3d.yaml}
      - id: boom
        particles: {effect: fx/explosion.effect.yaml}
      - id: boom_again
        particles: {effect: fx/explosion.effect.yaml}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	// A scene-only resolver cannot open the effect, so only the scene's own references are reported.
	shallow, err := sceneformat.Dependencies(doc, nil)
	if err != nil {
		t.Fatalf("Dependencies(nil): %v", err)
	}
	wantShallow := []sceneformat.Dependency{
		{Kind: sceneformat.DependencyEffect, Path: "fx/explosion.effect.yaml"},
		{Kind: sceneformat.DependencyParticles3D, Path: "fx/torch.particles3d.yaml"},
	}
	if !slices.Equal(shallow, wantShallow) {
		t.Fatalf("Dependencies(nil) =\n%v\nwant\n%v", shallow, wantShallow)
	}

	reads := map[string]int{}
	fsys := fstest.MapFS{"fx/explosion.effect.yaml": &fstest.MapFile{Data: []byte(effectYAML)}}
	deep, err := sceneformat.Dependencies(doc, countingFileResolver{FSAssets: sceneformat.FSAssets{FS: fsys}, reads: reads})
	if err != nil {
		t.Fatalf("Dependencies(FSAssets): %v", err)
	}
	wantDeep := []sceneformat.Dependency{
		{Kind: sceneformat.DependencyEffect, Path: "fx/explosion.effect.yaml"},
		{Kind: sceneformat.DependencyParticles, Path: "fx/sparks.particles.yaml"},
		{Kind: sceneformat.DependencyParticles3D, Path: "fx/embers.particles3d.yaml"},
		{Kind: sceneformat.DependencyParticles3D, Path: "fx/torch.particles3d.yaml"},
	}
	if !slices.Equal(deep, wantDeep) {
		t.Fatalf("Dependencies(FSAssets) =\n%v\nwant\n%v", deep, wantDeep)
	}
	if reads["fx/explosion.effect.yaml"] != 1 {
		t.Fatalf("effect read %d times, want once for two objects naming it", reads["fx/explosion.effect.yaml"])
	}

	// A missing or malformed effect file fails with its path.
	if _, err := sceneformat.Dependencies(doc, sceneformat.FSAssets{FS: fstest.MapFS{}}); err == nil || !strings.Contains(err.Error(), "fx/explosion.effect.yaml") {
		t.Fatalf("Dependencies missing effect err = %v, want effect path", err)
	}
	bad := fstest.MapFS{"fx/explosion.effect.yaml": &fstest.MapFile{Data: []byte("version: 1\nemitters:\n  - bogus: 1\n")}}
	if _, err := sceneformat.Dependencies(doc, sceneformat.FSAssets{FS: bad}); err == nil || !strings.Contains(err.Error(), "fx/explosion.effect.yaml") {
		t.Fatalf("Dependencies malformed effect err = %v, want effect path", err)
	}
}

// countingFileResolver counts ReadFile calls per path.
type countingFileResolver struct {
	sceneformat.FSAssets
	reads map[string]int
}

func (r countingFileResolver) ReadFile(p string) ([]byte, error) {
	r.reads[p]++
	return r.FSAssets.ReadFile(p)
}
