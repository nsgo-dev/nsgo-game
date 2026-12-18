package yamlmerge_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/yamlmerge"
	_ "github.com/nsgo-dev/nsgo-game/internal/yamlmerge/allformats"
	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

func TestMergeDataTableIndependentRowsAndSameFieldConflict(t *testing.T) {
	base := []byte(`version: 1
rows:
  - id: sword
    damage: 12
    cooldown: 400ms
    tags: [melee]
  - id: bow
    damage: 8
    cooldown: 1s
    tags: [ranged]
`)
	ours := []byte(`version: 1
rows:
  - id: sword
    damage: 15
    cooldown: 400ms
    tags: [melee]
  - id: bow
    damage: 8
    cooldown: 1s
    tags: [ranged]
  - id: axe
    damage: 18
    cooldown: 700ms
    tags: [melee]
`)
	theirs := []byte(`version: 1
rows:
  - id: sword
    damage: 12
    cooldown: 350ms
    tags: [melee]
  - id: bow
    damage: 8
    cooldown: 1s
    tags: [ranged]
  - id: staff
    damage: 10
    cooldown: 500ms
    tags: [magic]
`)

	res, err := yamlmerge.Merge(base, ours, theirs, "data/weapons.yaml")
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	if res.FormatName != "datatable" {
		t.Errorf("FormatName = %q, want datatable", res.FormatName)
	}
	doc, err := datatable.ParseDocument("data/weapons.yaml", res.Encoded)
	if err != nil {
		t.Fatalf("ParseDocument: %v\n%s", err, res.Encoded)
	}
	if doc.RowCount() != 4 {
		t.Fatalf("RowCount = %d, want 4\n%s", doc.RowCount(), res.Encoded)
	}
	// Sword kept ours's damage (15) AND theirs's cooldown (350ms).
	if v, ok := doc.Cell(0, "damage"); !ok || v.Text != "15" {
		t.Errorf("sword.damage = %+v, want 15", v)
	}
	if v, ok := doc.Cell(0, "cooldown"); !ok || v.Text != "350ms" {
		t.Errorf("sword.cooldown = %+v, want 350ms", v)
	}

	// Same-field edit on sword.damage produces a conflict report.
	theirsConflict := []byte(`version: 1
rows:
  - id: sword
    damage: 20
    cooldown: 400ms
    tags: [melee]
  - id: bow
    damage: 8
    cooldown: 1s
    tags: [ranged]
`)
	cres, err := yamlmerge.Merge(base, ours, theirsConflict, "data/weapons.yaml")
	if err != nil {
		t.Fatalf("Merge conflict: %v", err)
	}
	if !cres.HasConflicts() || len(cres.Conflicts) != 1 {
		t.Fatalf("conflicts = %+v, want 1", cres.Conflicts)
	}
	c := cres.Conflicts[0]
	if c.Kind != yamlmerge.ConflictField || c.Scope != "item" || c.Target != "rows[sword]" || c.Field != "damage" || c.Base != int64(12) || c.Ours != int64(15) || c.Theirs != int64(20) {
		t.Errorf("conflict = %+v", c)
	}

	// Resolving interactively with theirs keeps axe (auto-merged from ours) and sword.damage=20.
	resolved, err := yamlmerge.Resolve(cres, map[string]yamlmerge.Resolution{
		c.GroupKey(): {Kind: yamlmerge.ResolveTheirs},
	}, true)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	rdoc, err := datatable.ParseDocument("data/weapons.yaml", resolved)
	if err != nil {
		t.Fatalf("ParseDocument resolved: %v\n%s", err, resolved)
	}
	if rdoc.RowCount() != 3 {
		t.Fatalf("resolved RowCount = %d, want 3 (sword, bow, axe)", rdoc.RowCount())
	}
	if v, ok := rdoc.Cell(0, "damage"); !ok || v.Text != "20" {
		t.Errorf("resolved sword.damage = %+v, want 20", v)
	}
}

func TestMergeStringTableIndependentKeysAndConflict(t *testing.T) {
	base := []byte(`version: 1
locale: en
strings:
  hud.score: 'Score: {score}'
  menu.play: Play
plurals:
  coins:
    one: '{count} coin'
    other: '{count} coins'
`)
	ours := []byte(`version: 1
locale: en
strings:
  hud.score: 'Score: {score}'
  menu.options: Options
  menu.play: Play
plurals:
  coins:
    zero: No coins
    one: '{count} coin'
    other: '{count} coins'
`)
	theirs := []byte(`version: 1
locale: en
strings:
  hud.score: 'Score: {score}'
  menu.play: Play
  menu.quit: Quit
plurals:
  coins:
    one: '{count} coin'
    other: '{count} coins'
  hearts:
    one: '{count} heart'
    other: '{count} hearts'
`)

	res, err := yamlmerge.Merge(base, ours, theirs, "locales/en.yaml")
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	if res.FormatName != "stringtable" {
		t.Errorf("FormatName = %q, want stringtable", res.FormatName)
	}
	st, err := l10n.ParseYAML(res.Encoded)
	if err != nil {
		t.Fatalf("l10n.ParseYAML: %v\n%s", err, res.Encoded)
	}
	if st.Strings["menu.options"] != "Options" || st.Strings["menu.quit"] != "Quit" {
		t.Errorf("strings = %#v", st.Strings)
	}
	if st.Plurals["coins"].Zero != "No coins" || st.Plurals["hearts"].One != "{count} heart" {
		t.Errorf("plurals = %#v", st.Plurals)
	}

	// Conflicting edit on the same string key.
	oursC := []byte("version: 1\nlocale: en\nstrings:\n  menu.play: Start\n")
	theirsC := []byte("version: 1\nlocale: en\nstrings:\n  menu.play: Begin\n")
	cres, err := yamlmerge.Merge(base, oursC, theirsC, "locales/en.yaml")
	if err != nil {
		t.Fatalf("Merge conflict: %v", err)
	}
	if !cres.HasConflicts() {
		t.Fatal("expected conflict on strings.menu.play")
	}
	found := false
	for _, c := range cres.Conflicts {
		if c.Scope == "entry" && c.Target == "strings.menu.play" && c.Ours == "Start" && c.Theirs == "Begin" {
			found = true
		}
	}
	if !found {
		t.Errorf("conflicts = %+v, want strings.menu.play Start vs Begin", cres.Conflicts)
	}
}

func TestMergePrefabComponentsAndResolveFields(t *testing.T) {
	base := []byte(`version: 1
name: slime
components:
  patrol:
    speed: 32
    turn_pause: 0.4
  hurtbox:
    w: 26
    h: 16
`)
	ours := []byte(`version: 1
name: slime
components:
  patrol:
    speed: 40
    turn_pause: 0.4
    turn_at_ledges: true
  hurtbox:
    w: 26
    h: 16
  jump:
    height: 48
`)
	theirs := []byte(`version: 1
name: slime
components:
  patrol:
    speed: 28
    turn_pause: 0.6
  hurtbox:
    w: 26
    h: 16
  sound:
    hop: audio/slime_hop.ogg
`)

	res, err := yamlmerge.Merge(base, ours, theirs, "prefabs/slime.prefab.yaml")
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.FormatName != "prefab" {
		t.Errorf("FormatName = %q, want prefab", res.FormatName)
	}
	if len(res.Conflicts) != 1 {
		t.Fatalf("conflicts = %+v, want 1 (components.patrol.speed)", res.Conflicts)
	}
	c := res.Conflicts[0]
	if c.Scope != "entry" || c.Target != "components.patrol" || c.Field != "speed" || c.Base != int64(32) || c.Ours != int64(40) || c.Theirs != int64(28) {
		t.Errorf("conflict = %+v", c)
	}

	// ResolveFields keeps turn_at_ledges (ours), turn_pause: 0.6 (theirs), jump (ours), sound (theirs), and picks theirs's speed (28).
	resolved, err := yamlmerge.Resolve(res, map[string]yamlmerge.Resolution{
		c.GroupKey(): {
			Kind:       yamlmerge.ResolveFields,
			FieldSides: map[string]yamlmerge.ResolutionKind{"speed": yamlmerge.ResolveTheirs},
		},
	}, true)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	s := string(resolved)
	for _, want := range []string{"speed: 28", "turn_pause: 0.6", "turn_at_ledges: true", "height: 48", "hop: audio/slime_hop.ogg"} {
		if !strings.Contains(s, want) {
			t.Errorf("resolved prefab missing %q:\n%s", want, s)
		}
	}
}

func TestMergeScreenStatesCutsceneTilesetResourceAndProject(t *testing.T) {
	t.Run("screen_nested_children", func(t *testing.T) {
		base := []byte(`version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: status
    type: vbox
    children:
      - id: hearts
        type: sprite_row
        sprite: art/heart.png
        spriteCount: 3
`)
		ours := []byte(`version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: status
    type: vbox
    children:
      - id: hearts
        type: sprite_row
        sprite: art/heart.png
        spriteCount: 5
      - id: coins
        type: label
        textKey: hud.coins
`)
		theirs := []byte(`version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: status
    type: vbox
    children:
      - id: hearts
        type: sprite_row
        sprite: art/heart.png
        spriteCount: 3
      - id: keys
        type: label
        textKey: hud.keys
`)
		res, err := yamlmerge.Merge(base, ours, theirs, "screens/hud.screen.yaml")
		if err != nil || res.HasConflicts() {
			t.Fatalf("Merge screen = conflicts=%+v err=%v", res.Conflicts, err)
		}
		doc, err := gameui.ParseScreen(res.Encoded)
		if err != nil {
			t.Fatalf("ParseScreen: %v\n%s", err, res.Encoded)
		}
		if len(doc.Nodes) != 1 || len(doc.Nodes[0].Children) != 3 {
			t.Fatalf("merged children = %+v, want 3 (hearts, coins, keys)", doc.Nodes)
		}
	})

	t.Run("states", func(t *testing.T) {
		base := []byte(`version: 1
name: Knight
entry: idle
states:
  - name: idle
    clip: anim/idle.animation.yaml
`)
		ours := []byte(`version: 1
name: Knight
entry: idle
states:
  - name: idle
    clip: anim/idle.animation.yaml
  - name: run
    clip: anim/run.animation.yaml
`)
		theirs := []byte(`version: 1
name: Knight
entry: idle
states:
  - name: idle
    clip: anim/idle.animation.yaml
  - name: jump
    clip: anim/jump.animation.yaml
`)
		res, err := yamlmerge.Merge(base, ours, theirs, "anim/knight.states.yaml")
		if err != nil || res.HasConflicts() {
			t.Fatalf("Merge states = conflicts=%+v err=%v", res.Conflicts, err)
		}
		doc, err := animclip.ParseStateMachine(res.Encoded)
		if err != nil {
			t.Fatalf("ParseStateMachine: %v\n%s", err, res.Encoded)
		}
		if len(doc.States) != 3 {
			t.Fatalf("states = %+v, want 3", doc.States)
		}
	})

	t.Run("cutscene", func(t *testing.T) {
		base := []byte(`version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 10s
tracks:
  - id: camera
    name: Camera
    kind: camera
    clips:
      - id: cam1
        start: 0s
        duration: 2s
        action: hold
        target: door
`)
		ours := []byte(`version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 10s
tracks:
  - id: camera
    name: Camera
    kind: camera
    clips:
      - id: cam1
        start: 0s
        duration: 2s
        action: hold
        target: door
      - id: cam2
        start: 2s
        duration: 3s
        action: pan
        target: knight
`)
		theirs := []byte(`version: 2
kind: timeline
scene: scenes/level_01.scene.yaml
length: 10s
tracks:
  - id: camera
    name: Camera
    kind: camera
    clips:
      - id: cam1
        start: 0s
        duration: 2s
        action: hold
        target: door
  - id: dialogue
    name: Dialogue
    kind: dialogue
    clips:
      - id: dl1
        start: 1s
        duration: 2s
        line: intro.01
`)
		res, err := yamlmerge.Merge(base, ours, theirs, "cutscenes/intro.cutscene.yaml")
		if err != nil || res.HasConflicts() {
			t.Fatalf("Merge cutscene = conflicts=%+v err=%v", res.Conflicts, err)
		}
		if _, err := cutscene.Parse(res.Encoded); err != nil {
			t.Fatalf("cutscene.Parse: %v\n%s", err, res.Encoded)
		}
	})

	t.Run("tileset", func(t *testing.T) {
		base := []byte(`version: 1
name: cave
tileWidth: 16
tileHeight: 16
image: tiles/cave.png
columns: 4
tileCount: 8
tiles:
  - id: 0
    solid: true
`)
		ours := []byte(`version: 1
name: cave
tileWidth: 16
tileHeight: 16
image: tiles/cave.png
columns: 4
tileCount: 8
tiles:
  - id: 0
    solid: true
  - id: 2
    solid: true
`)
		theirs := []byte(`version: 1
name: cave
tileWidth: 16
tileHeight: 16
image: tiles/cave.png
columns: 4
tileCount: 8
tiles:
  - id: 0
    solid: true
  - id: 1
    solid: true
`)
		res, err := yamlmerge.Merge(base, ours, theirs, "tilesets/cave.tileset.yaml")
		if err != nil || res.HasConflicts() {
			t.Fatalf("Merge tileset = conflicts=%+v err=%v", res.Conflicts, err)
		}
		doc, err := tilemap.ParseTileset(res.Encoded)
		if err != nil {
			t.Fatalf("ParseTileset: %v\n%s", err, res.Encoded)
		}
		if len(doc.Tiles) != 3 || doc.Tiles[0].ID != 0 || doc.Tiles[1].ID != 1 || doc.Tiles[2].ID != 2 {
			t.Fatalf("tiles = %+v, want [0, 1, 2]", doc.Tiles)
		}
	})

	t.Run("resource_material", func(t *testing.T) {
		base := []byte("type: material\nversion: 1\nname: Stone\nbaseColor: '#8a8f99'\nroughness: 0.9\n")
		ours := []byte("type: material\nversion: 1\nname: Stone\nbaseColor: '#707580'\nroughness: 0.9\n")
		theirs := []byte("type: material\nversion: 1\nname: Stone\nbaseColor: '#8a8f99'\nroughness: 0.7\n")
		res, err := yamlmerge.Merge(base, ours, theirs, "materials/stone.material.yaml")
		if err != nil || res.HasConflicts() {
			t.Fatalf("Merge material = conflicts=%+v err=%v", res.Conflicts, err)
		}
		if _, err := resource.Parse(res.Encoded); err != nil {
			t.Fatalf("resource.Parse: %v\n%s", err, res.Encoded)
		}
	})

	t.Run("project_game_yaml", func(t *testing.T) {
		base := []byte(`version: 1
name: Cave
id: dev.nsgo.cave
appVersion: 0.1.0
window:
  width: 640
  height: 360
autoload:
  mainScene: title
  scenes:
    - name: title
      path: scenes/title.scene.yaml
`)
		ours := []byte(`version: 1
name: Cave
id: dev.nsgo.cave
appVersion: 0.1.0
window:
  width: 640
  height: 360
autoload:
  mainScene: title
  scenes:
    - name: title
      path: scenes/title.scene.yaml
    - name: level1
      path: scenes/level1.scene.yaml
`)
		theirs := []byte(`version: 1
name: Cave
id: dev.nsgo.cave
appVersion: 0.1.0
window:
  width: 640
  height: 360
autoload:
  mainScene: title
  scenes:
    - name: title
      path: scenes/title.scene.yaml
    - name: level2
      path: scenes/level2.scene.yaml
`)
		res, err := yamlmerge.Merge(base, ours, theirs, "game.yaml")
		if err != nil || res.HasConflicts() {
			t.Fatalf("Merge game.yaml = conflicts=%+v err=%v", res.Conflicts, err)
		}
		pf, err := project.Parse(res.Encoded)
		if err != nil {
			t.Fatalf("project.Parse: %v\n%s", err, res.Encoded)
		}
		if len(pf.Autoload.Scenes) != 3 {
			t.Fatalf("autoload scenes = %+v, want 3", pf.Autoload.Scenes)
		}
	})
}

func TestSecurityAndEdgeCases(t *testing.T) {
	t.Run("alias_bomb_rejected_without_oom", func(t *testing.T) {
		bomb := []byte(`
a: &a [1, 1, 1, 1, 1, 1, 1, 1, 1, 1]
b: &b [*a, *a, *a, *a, *a, *a, *a, *a, *a, *a]
c: &c [*b, *b, *b, *b, *b, *b, *b, *b, *b, *b]
d: &d [*c, *c, *c, *c, *c, *c, *c, *c, *c, *c]
e: &e [*d, *d, *d, *d, *d, *d, *d, *d, *d, *d]
f: &f [*e, *e, *e, *e, *e, *e, *e, *e, *e, *e]
g: &g [*f, *f, *f, *f, *f, *f, *f, *f, *f, *f]
`)
		_, err := yamlmerge.ParseDocumentValue(bomb)
		if err == nil || !strings.Contains(err.Error(), "expanded node limit") {
			t.Fatalf("ParseDocumentValue(bomb) err = %v, want expanded node limit error", err)
		}
	})

	t.Run("duplicate_keys_and_merge_keys_rejected", func(t *testing.T) {
		if _, err := yamlmerge.ParseDocumentValue([]byte("a: 1\na: 2\n")); err == nil || !strings.Contains(err.Error(), "duplicate mapping key") {
			t.Fatalf("duplicate key err = %v", err)
		}
		if _, err := yamlmerge.ParseDocumentValue([]byte("base: &b\n  x: 1\nchild:\n  <<: *b\n")); err == nil || !strings.Contains(err.Error(), "merge keys") {
			t.Fatalf("merge key err = %v", err)
		}
		if _, err := yamlmerge.ParseDocumentValue([]byte("[1, 2]: bad\n")); err == nil || !strings.Contains(err.Error(), "must be scalars") {
			t.Fatalf("complex key err = %v", err)
		}
	})

	t.Run("keyed_sequence_duplicate_key_or_non_mapping_falls_back_to_conflict", func(t *testing.T) {
		base := []byte("version: 1\nrows:\n  - id: a\n    v: 1\n")
		ours := []byte("version: 1\nrows:\n  - id: a\n    v: 1\n  - id: a\n    v: 2\n")
		theirs := []byte("version: 1\nrows:\n  - id: a\n    v: 1\n  - id: b\n    v: 3\n")
		res, err := yamlmerge.MergeWithFormat(base, ours, theirs, "test.yaml", &yamlmerge.Format{
			Name:  "test",
			Lists: []yamlmerge.ListKeySpec{{Path: "rows", Fields: []string{"id"}, Label: "row"}},
		})
		if err != nil {
			t.Fatalf("Merge: %v", err)
		}
		if !res.HasConflicts() {
			t.Fatal("expected conflict when keyed sequence has duplicate keys")
		}

		oursNonMap := []byte("version: 1\nrows:\n  - id: a\n    v: 1\n  - plain-scalar\n")
		res2, err := yamlmerge.MergeWithFormat(base, oursNonMap, theirs, "test.yaml", &yamlmerge.Format{
			Name:  "test",
			Lists: []yamlmerge.ListKeySpec{{Path: "rows", Fields: []string{"id"}, Label: "row"}},
		})
		if err != nil {
			t.Fatalf("Merge non-map: %v", err)
		}
		if !res2.HasConflicts() {
			t.Fatal("expected conflict when keyed sequence contains non-mapping element")
		}
	})

	t.Run("monotonic_version_upgrade_and_validation_conflict_resolution", func(t *testing.T) {
		base := []byte("version: 1\nentry: idle\nstates:\n  - name: idle\n    clip: a.animation.yaml\n")
		ours := []byte("version: 2\nentry: idle\nstates:\n  - name: idle\n    clip: a.animation.yaml\n  - name: run\n    clip: b.animation.yaml\n")
		theirs := []byte("version: 1\nentry: idle\nstates:\n  - name: idle\n    clip: a.animation.yaml\n  - name: jump\n    clip: c.animation.yaml\n")
		res, err := yamlmerge.MergeWithFormat(base, ours, theirs, "custom.yaml", &yamlmerge.Format{
			Name:  "custom",
			Lists: []yamlmerge.ListKeySpec{{Path: "states", Fields: []string{"name"}, Label: "state"}},
		})
		if err != nil || res.HasConflicts() {
			t.Fatalf("monotonic version merge = conflicts=%+v err=%v", res.Conflicts, err)
		}
		if !strings.Contains(string(res.Encoded), "version: 2") {
			t.Fatalf("expected version: 2 in merged output:\n%s", res.Encoded)
		}

		// Validation conflict: ours sets entry to "run" (removing "jump"), theirs sets entry to "jump" (removing "run")
		// or canonicalize fails on combined state. Verify ResolveMine/ResolveTheirs/ResolveCustom replace root doc!
		vBase := []byte("version: 1\nname: Knight\nentry: idle\nstates:\n  - name: idle\n    clip: a.animation.yaml\n  - name: run\n    clip: b.animation.yaml\n")
		vOurs := []byte("version: 1\nname: Knight\nentry: run\nstates:\n  - name: idle\n    clip: a.animation.yaml\n  - name: run\n    clip: b.animation.yaml\n")
		vTheirs := []byte("version: 1\nname: Knight\nentry: idle\nstates:\n  - name: idle\n    clip: a.animation.yaml\n")
		vres, err := yamlmerge.Merge(vBase, vOurs, vTheirs, "anim/knight.states.yaml")
		if err != nil {
			t.Fatalf("Merge validation conflict: %v", err)
		}
		if len(vres.Conflicts) != 1 || vres.Conflicts[0].Kind != yamlmerge.ConflictValidation {
			t.Fatalf("conflicts = %+v, want 1 ConflictValidation", vres.Conflicts)
		}
		gk := vres.Conflicts[0].GroupKey()
		mineResolved, err := yamlmerge.Resolve(vres, map[string]yamlmerge.Resolution{
			gk: {Kind: yamlmerge.ResolveMine},
		}, true)
		if err != nil {
			t.Fatalf("Resolve(ResolveMine) on ConflictValidation: %v", err)
		}
		if _, err := animclip.ParseStateMachine(mineResolved); err != nil {
			t.Fatalf("ParseStateMachine(mineResolved): %v\n%s", err, mineResolved)
		}
		if !strings.Contains(string(mineResolved), "entry: run") {
			t.Errorf("mineResolved missing entry: run:\n%s", mineResolved)
		}

		theirsResolved, err := yamlmerge.Resolve(vres, map[string]yamlmerge.Resolution{
			gk: {Kind: yamlmerge.ResolveTheirs},
		}, true)
		if err != nil {
			t.Fatalf("Resolve(ResolveTheirs) on ConflictValidation: %v", err)
		}
		if _, err := animclip.ParseStateMachine(theirsResolved); err != nil {
			t.Fatalf("ParseStateMachine(theirsResolved): %v\n%s", err, theirsResolved)
		}
		if !strings.Contains(string(theirsResolved), "entry: idle") {
			t.Errorf("theirsResolved missing entry: idle:\n%s", theirsResolved)
		}

		customDoc, err := yamlmerge.ParseDocumentValue(vOurs)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := yamlmerge.Resolve(vres, map[string]yamlmerge.Resolution{
			gk: {Kind: yamlmerge.ResolveCustom, Custom: customDoc},
		}, true); err != nil {
			t.Fatalf("Resolve(ResolveCustom) on ConflictValidation: %v", err)
		}
		if _, err := yamlmerge.Resolve(vres, map[string]yamlmerge.Resolution{
			gk: {Kind: yamlmerge.ResolveDelete},
		}, true); err == nil {
			t.Fatal("expected error when calling ResolveDelete on root document conflict")
		}
	})

	t.Run("large_int64_equality_preserves_precision", func(t *testing.T) {
		a, err := yamlmerge.ParseValue([]byte("9007199254740992\n"))
		if err != nil {
			t.Fatal(err)
		}
		b, err := yamlmerge.ParseValue([]byte("9007199254740993\n"))
		if err != nil {
			t.Fatal(err)
		}
		if yamlmerge.Equal(a, b) {
			t.Fatal("Equal(9007199254740992, 9007199254740993) = true, want false")
		}
		hexVal, err := yamlmerge.ParseValue([]byte("0x10\n"))
		if err != nil {
			t.Fatal(err)
		}
		decVal, err := yamlmerge.ParseValue([]byte("16\n"))
		if err != nil {
			t.Fatal(err)
		}
		if !yamlmerge.Equal(hexVal, decVal) {
			t.Fatal("Equal(0x10, 16) = false, want true")
		}
	})

	t.Run("to_plain_preserves_int64_range", func(t *testing.T) {
		v, err := yamlmerge.ParseValue([]byte("9007199254740993\n"))
		if err != nil {
			t.Fatal(err)
		}
		got, ok := v.ToPlain().(int64)
		if !ok || got != 9007199254740993 {
			t.Fatalf("ToPlain(9007199254740993) = %T(%v), want int64(9007199254740993)", v.ToPlain(), v.ToPlain())
		}

		neg, err := yamlmerge.ParseValue([]byte("-9223372036854775808\n"))
		if err != nil {
			t.Fatal(err)
		}
		gotNeg, ok := neg.ToPlain().(int64)
		if !ok || gotNeg != -9223372036854775808 {
			t.Fatalf("ToPlain(MinInt64) = %T(%v), want int64(-9223372036854775808)", neg.ToPlain(), neg.ToPlain())
		}

		// Integers outside signed 64-bit range fall back to their scalar string representation.
		huge, err := yamlmerge.ParseValue([]byte("18446744073709551615\n"))
		if err != nil {
			t.Fatal(err)
		}
		if gotHuge, ok := huge.ToPlain().(string); !ok || gotHuge != "18446744073709551615" {
			t.Fatalf("ToPlain(MaxUint64) = %T(%v), want string(18446744073709551615)", huge.ToPlain(), huge.ToPlain())
		}
	})
}
