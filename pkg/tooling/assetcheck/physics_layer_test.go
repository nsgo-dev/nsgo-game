package assetcheck_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

const (
	wallsTilesetYAML = `version: 2
name: walls
tileWidth: 16
tileHeight: 16
image: tiles/cave.png
columns: 2
tileCount: 4
physicsLayers:
  - name: walls
  - name: water
tiles:
  - id: 0
    physics:
      walls: {}
  - id: 1
    physics:
      walls: {}
    alternatives:
      - alt: 1
        flipH: true
        shapes:
          - {kind: rect, width: 8, height: 16}
`
	// typedMap is a Tiled map of two tilesets, of which only the first has tile collision with a class.
	typedMap = `{
  "width": 2, "height": 1, "tilewidth": 16, "tileheight": 16, "orientation": "orthogonal",
  "tilesets": [
    {"firstgid": 1, "source": "typed.tsj"},
    {"firstgid": 3, "source": "tiles.tsj"}
  ],
  "layers": [{"type": "tilelayer", "name": "ground", "width": 2, "height": 1, "data": [1, 3]}]
}
`
	typedTileset = `{
  "name": "typed", "tilewidth": 16, "tileheight": 16, "tilecount": 2, "columns": 2,
  "imagewidth": 32, "imageheight": 16, "image": "../atlases/tiles.png",
  "tiles": [
    {"id": 0, "objectgroup": {"objects": [
      {"id": 1, "type": "walls", "x": 0, "y": 0, "width": 16, "height": 16},
      {"id": 2, "class": "water", "x": 0, "y": 0, "width": 16, "height": 8}
    ]}},
    {"id": 1, "objectgroup": {"objects": [{"id": 1, "name": "untyped", "x": 0, "y": 0, "width": 16, "height": 16}]}}
  ]
}
`
	typedTMX = `<?xml version="1.0" encoding="UTF-8"?>
<map version="1.10" orientation="orthogonal" width="1" height="1" tilewidth="16" tileheight="16">
 <tileset firstgid="1" source="typed.tsx"/>
 <layer id="1" name="ground" width="1" height="1"><data encoding="csv">1</data></layer>
</map>
`
	typedTSX = `<?xml version="1.0" encoding="UTF-8"?>
<tileset name="typed" tilewidth="16" tileheight="16" tilecount="2" columns="2">
 <image source="../atlases/tiles.png" width="32" height="16"/>
 <tile id="0"><objectgroup><object id="1" type="walls" x="0" y="0" width="16" height="16"/></objectgroup></tile>
</tileset>
`
	yamlGround = `    tilemap:
      tilesetFile: tilesets/walls.tileset.yaml
      tileWidth: 16
      tileHeight: 16
      width: 2
      height: 1
      tileLayers:
        - name: floor
          rows:
            - 0 1a1
`
	// shadow is an occluder2d object list entry reading physics layer %s, and carve the same for navregion2d.
	shadow = `      - id: shadow
        components:
          occluder2d:
            version: 2
            shape: tilemap
            physicsLayer: %s
`
	carve = `      - id: carve
        components:
          navregion2d:
            points: [[0, 0], [32, 0], [32, 16], [0, 16]]
            subtractTileCollision: true
            physicsLayer: %s
`
)

// physicsProject is project with a YAML tileset and Tiled maps that have the physics layers walls and water.
func physicsProject(t *testing.T) fstest.MapFS {
	fsys := project(t)
	fsys["tilesets/walls.tileset.yaml"] = &fstest.MapFile{Data: []byte(wallsTilesetYAML)}
	fsys["tiles/cave.png"] = &fstest.MapFile{Data: pngBytes(t, 32, 32)}
	fsys["maps/typed.tmj"] = &fstest.MapFile{Data: []byte(typedMap)}
	fsys["maps/typed.tsj"] = &fstest.MapFile{Data: []byte(typedTileset)}
	fsys["maps/typed.tmx"] = &fstest.MapFile{Data: []byte(typedTMX)}
	fsys["maps/typed.tsx"] = &fstest.MapFile{Data: []byte(typedTSX)}
	return fsys
}

// physicsWarnings returns r's warnings as "file:line [object]: message", and fails on any problem but those in allowed files.
func physicsWarnings(t *testing.T, r *assetcheck.Report, allowed ...string) []string {
	t.Helper()
	for _, p := range r.Problems {
		if !slices.Contains(allowed, p.File) {
			t.Fatalf("unexpected problems:\n%s", problems(r))
		}
	}
	var out []string
	for _, w := range r.Warnings {
		out = append(out, fmt.Sprintf("%s:%d [%s]: %s", w.File, w.Line, w.Object, w.Message))
	}
	return out
}

func ground(tilemap string) string {
	return "version: 4\nlayers:\n  - name: ground\n" + tilemap + "    objects:\n"
}

// TestTilePhysicsLayerNamesMatchRuntime checks that, whatever holds the tilesets, a name warns exactly when the tilemap Build makes has no physics layer of it.
func TestTilePhysicsLayerNamesMatchRuntime(t *testing.T) {
	streamed := `    tilemap:
      tilesetFile: tilesets/walls.tileset.yaml
      tileWidth: 16
      tileHeight: 16
      chunks: {dir: maps/chunks, size: 2}
      tileLayers:
        - name: floor
`
	for _, m := range []struct{ name, tilemap, have string }{
		{"yaml layered", yamlGround, `"walls", "water"`},
		{"yaml single grid", "    tilemap: {tilesetFile: tilesets/walls.tileset.yaml, tileWidth: 16, tileHeight: 16, width: 1, height: 1, data: [1]}\n", `"walls", "water"`},
		{"yaml streamed", streamed, `"walls", "water"`},
		{"yaml without layers", "    tilemap: {tilesetFile: tilesets/cave.tileset.yaml, tileWidth: 16, tileHeight: 16, width: 1, height: 1, data: [1]}\n", "none"},
		{"tiled json", "    tilemap: {source: maps/typed.tmj}\n", `"walls", "water"`},
		{"tiled xml", "    tilemap: {source: maps/typed.tmx}\n", `"walls"`},
		{"ldtk", "    tilemap: {source: world.ldtk, level: Level_0}\n", "none"},
	} {
		for _, name := range []string{"walls", "water", "Walls", "untyped", "wals"} {
			t.Run(m.name+"/"+name, func(t *testing.T) {
				fsys := physicsProject(t)
				fsys["tilesets/cave.tileset.yaml"] = &fstest.MapFile{Data: []byte(caveTilesetYAML)}
				fsys["maps/chunks/floor/chunk_0_0.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nx: 0\n\"y\": 0\nsize: 2\nruns:\n  - 1*4\n")}
				scene := ground(m.tilemap) + fmt.Sprintf(shadow, name) + fmt.Sprintf(carve, name)
				fsys["scenes/s.scene.yaml"] = &fstest.MapFile{Data: []byte(scene)}

				doc, err := sceneformat.Parse([]byte(scene))
				if err != nil {
					t.Fatal(err)
				}
				built, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys})
				if err != nil {
					t.Fatal(err)
				}
				var want []string
				if _, ok := built.Layer("ground").Map.PhysicsLayer(name); !ok {
					line := lineOf(t, scene, "physicsLayer: "+name)
					want = []string{
						fmt.Sprintf(`scenes/s.scene.yaml:%d [shadow]: object "shadow" component "occluder2d" field "physicsLayer": no tileset of layer "ground"'s tilemap has a physics layer %q (they have %s), so no tile casts a shadow for it`, line, name, m.have),
						fmt.Sprintf(`scenes/s.scene.yaml:%d [carve]: object "carve" component "navregion2d" field "physicsLayer": no tileset of layer "ground"'s tilemap has a physics layer %q (they have %s), so it cuts no tile out of the navigation mesh`, line+6, name, m.have),
					}
				}
				if got := physicsWarnings(t, mustCheck(t, fsys)); !slices.Equal(got, want) {
					t.Fatalf("warnings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
				}
			})
		}
	}
}

func TestTilePhysicsLayerTargets(t *testing.T) {
	const (
		tiledGround = "    tilemap: {source: maps/typed.tmj}\n"
		plain       = "  - name: plain\n    tilemap: {source: maps/level.tmj}\n"
		actors      = "  - name: actors\n    objects:\n"
		two         = "version: 4\nlayers:\n  - name: ground\n" + yamlGround
	)
	bad := fmt.Sprintf(shadow, "wals")
	badCarve := fmt.Sprintf(carve, "wals")
	for _, tc := range []struct {
		name  string
		files map[string]string
		// want holds "file marker [object] text" for each warning: the line is that of marker in the file, and text is in the message.
		want [][4]string
		// broken are files whose problems the case brings on purpose.
		broken []string
	}{
		{name: "empty", files: map[string]string{"scenes/s.scene.yaml": ground(yamlGround) + fmt.Sprintf(shadow, `""`) + fmt.Sprintf(carve, `""`)}},
		{name: "unused field", files: map[string]string{"scenes/s.scene.yaml": ground(yamlGround) +
			strings.Replace(bad, "shape: tilemap", "shape: rect", 1) +
			strings.Replace(badCarve, "subtractTileCollision: true", "subtractTileCollision: false", 1)}},
		{name: "named layer", files: map[string]string{"scenes/s.scene.yaml": two + plain + actors +
			bad + "            layer: ground\n" + badCarve + "            tileLayer: plain\n"},
			want: [][4]string{
				{"scenes/s.scene.yaml", "wals\n            layer: ground", "shadow", `layer "ground"'s tilemap has a physics layer "wals" (they have "walls", "water")`},
				{"scenes/s.scene.yaml", "wals\n            tileLayer: plain", "carve", `layer "plain"'s tilemap has a physics layer "wals" (they have none)`},
			}},
		{name: "named layer without a tilemap", files: map[string]string{"scenes/s.scene.yaml": two + actors +
			bad + "            layer: actors\n" + badCarve + "            tileLayer: gone\n"}},
		{name: "every tilemap, one has it", files: map[string]string{"scenes/s.scene.yaml": two + plain + actors + fmt.Sprintf(shadow, "walls") + fmt.Sprintf(carve, "water")}},
		{name: "every tilemap, none has it", files: map[string]string{"scenes/s.scene.yaml": two + plain + "  - name: hud\n    space: screen\n    tilemap: {source: maps/typed.tmj}\n" + actors + bad},
			want: [][4]string{{"scenes/s.scene.yaml", "wals", "shadow", `the tilemaps of layers "ground", "plain" has a physics layer "wals" (they have "walls", "water")`}}},
		{name: "every tilemap, one does not load", files: map[string]string{"maps/bad.tmj": "{", "scenes/s.scene.yaml": two + "  - name: plain\n    tilemap: {source: maps/bad.tmj}\n" + actors + bad}, broken: []string{"maps/bad.tmj"}},
		{name: "tileset does not load", files: map[string]string{"tilesets/walls.tileset.yaml": "version: 2\nbogus: 1\n", "scenes/s.scene.yaml": ground(yamlGround) + bad}, broken: []string{"tilesets/walls.tileset.yaml"}},
		{name: "missing map", files: map[string]string{"scenes/s.scene.yaml": ground("    tilemap: {source: maps/gone.tmj}\n") + bad}, broken: []string{"scenes/s.scene.yaml"}},
		{name: "atlas grid", files: map[string]string{"scenes/s.scene.yaml": ground("    tilemap: {tileWidth: 16, tileHeight: 16, width: 1, height: 1, tileset: tiles, data: [1]}\n") + bad}},
		{name: "ref", files: map[string]string{"scenes/s.scene.yaml": "version: 4\ntilemaps:\n  grid: {source: maps/typed.tmj}\nlayers:\n  - name: ground\n    tilemap: {ref: grid}\n    objects:\n" + bad},
			want: [][4]string{{"scenes/s.scene.yaml", "wals", "shadow", `"wals"`}}},
		{name: "child object", files: map[string]string{"scenes/s.scene.yaml": ground(tiledGround) + "      - id: group\n        children:\n" + "    " + strings.ReplaceAll(strings.TrimSuffix(bad, "\n"), "\n", "\n    ") + "\n"},
			want: [][4]string{{"scenes/s.scene.yaml", "wals", "shadow", `"wals"`}}},
		{name: "prefab", files: map[string]string{
			"prefabs/lamp.scene.yaml": "version: 4\nlayers:\n  - name: main\n    objects:\n" + bad,
			"scenes/s.scene.yaml": ground(yamlGround) + "      - id: a\n        scene: prefabs/lamp.scene.yaml\n" +
				"      - id: b\n        scene: prefabs/lamp.scene.yaml\n        overrides:\n          shadow:\n            components:\n              occluder2d: {version: 2, shape: tilemap, physicsLayer: walls}\n" +
				"      - id: c\n        scene: prefabs/lamp.scene.yaml\n        overrides:\n          shadow:\n            components:\n              occluder2d: {version: 2, shape: tilemap, physicsLayer: typo}\n",
		}, want: [][4]string{
			{"scenes/s.scene.yaml", "scene: prefabs/lamp.scene.yaml", "a", `object "a/shadow" component "occluder2d"`},
			{"scenes/s.scene.yaml", "typo", "c/shadow", `"typo"`},
		}},
		{name: "unresolvable instance", files: map[string]string{"scenes/s.scene.yaml": ground(yamlGround) + bad + "      - id: a\n        scene: prefabs/gone.scene.yaml\n"}, broken: []string{"scenes/s.scene.yaml"}},
		{name: "inherited", files: map[string]string{
			"scenes/base.scene.yaml": ground(yamlGround) + bad + "      - id: fine\n        components:\n          occluder2d: {version: 2, shape: tilemap, physicsLayer: walls}\n",
			"scenes/s.scene.yaml":    "version: 4\ninherits: scenes/base.scene.yaml\nlayerOverrides:\n  ground:\n    tilemap: {source: maps/level.tmj}\n",
		}, want: [][4]string{
			{"scenes/base.scene.yaml", "wals", "shadow", `"wals"`},
			{"scenes/s.scene.yaml", "inherits:", "", `object "fine" component "occluder2d"`},
		}},
		{name: "own object on an inherited tilemap", files: map[string]string{
			"scenes/base.scene.yaml": "version: 4\nlayers:\n  - name: ground\n" + yamlGround,
			"scenes/s.scene.yaml":    "version: 4\ninherits: scenes/base.scene.yaml\nlayers:\n" + actors + bad + "            layer: ground\n",
		}, want: [][4]string{{"scenes/s.scene.yaml", "wals", "shadow", `layer "ground"`}}},
		{name: "sub-level reads the composed scene's tilemaps", files: map[string]string{
			"scenes/part.layer.yaml": "version: 4\nlayers:\n" + plain + actors + fmt.Sprintf(shadow, "walls") + badCarve,
			"scenes/s.scene.yaml":    "version: 4\ndataLayers:\n  - name: part\n    file: scenes/part.layer.yaml\nlayers:\n  - name: ground\n" + yamlGround,
		}, want: [][4]string{{"scenes/s.scene.yaml", "file:", "", `object "carve" component "navregion2d"`}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fsys := physicsProject(t)
			for p, data := range tc.files {
				fsys[p] = &fstest.MapFile{Data: []byte(data)}
			}
			got := physicsWarnings(t, mustCheck(t, fsys), tc.broken...)
			ok := len(got) == len(tc.want)
			for i := 0; ok && i < len(got); i++ {
				w := tc.want[i]
				at := strings.Index(tc.files[w[0]], w[1])
				if at < 0 {
					t.Fatalf("%s holds no %q", w[0], w[1])
				}
				line := strings.Count(tc.files[w[0]][:at], "\n") + 1
				ok = strings.HasPrefix(got[i], fmt.Sprintf("%s:%d [%s]: ", w[0], line, w[2])) && strings.Contains(got[i], w[3])
			}
			if !ok {
				t.Fatalf("warnings:\n%s\nwant:\n%q", strings.Join(got, "\n"), tc.want)
			}
			if len(tc.broken) > 0 && !slices.ContainsFunc(mustCheck(t, fsys).Problems, func(p assetcheck.Problem) bool { return slices.Contains(tc.broken, p.File) }) {
				t.Fatalf("%v have no problem", tc.broken)
			}
		})
	}
}
