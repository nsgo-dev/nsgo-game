package sceneformat_test

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestGroupsFormatEncodeRoundTripAndValidation(t *testing.T) {
	// Works on version 1 as well as version 4 (version stays unchanged).
	raw := []byte(`version: 1
name: Group Room
layers:
  - name: world
    objects:
      - id: door_a
        name: Main Door
        groups: [interactable, doors, doors]
        children:
          - id: latch
            groups: [metal_part, interactable]
`)
	doc, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse valid groups: %v", err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	// Encode sorts and deduplicates groups without mutating doc.
	reparsed, err := sceneformat.Parse(encoded)
	if err != nil {
		t.Fatalf("Parse encoded: %v", err)
	}
	if got := reparsed.Layers[0].Objects[0].Groups; !slices.Equal(got, []string{"doors", "interactable"}) {
		t.Fatalf("door_a.Groups = %v, want [doors interactable]", got)
	}
	if got := reparsed.Layers[0].Objects[0].Children[0].Groups; !slices.Equal(got, []string{"interactable", "metal_part"}) {
		t.Fatalf("latch.Groups = %v, want [interactable metal_part]", got)
	}
	// Lossless round trip: re-encoding produces byte-for-byte identical YAML.
	encoded2, err := sceneformat.Encode(reparsed)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(encoded, encoded2) {
		t.Fatalf("round-trip drift:\n--- first ---\n%s\n--- second ---\n%s", encoded, encoded2)
	}

	// Unknown fields are still refused.
	badUnknown := []byte(`version: 1
layers:
  - name: world
    objects:
      - id: door_a
        groups: [doors]
        extraField: true
`)
	if _, err := sceneformat.Parse(badUnknown); err == nil {
		t.Fatal("expected unknown field to be refused")
	}

	// Malformed group names report exact file, line, and field path.
	cases := []struct {
		name     string
		yaml     string
		wantLine int
		wantPath string
	}{
		{
			name:     "empty group",
			yaml:     "version: 1\nlayers:\n  - name: world\n    objects:\n      - id: a\n        groups:\n          - doors\n          - \"\"\n",
			wantLine: 8,
			wantPath: "layers[0].objects[0].groups[1]",
		},
		{
			name:     "whitespace in group",
			yaml:     "version: 1\nlayers:\n  - name: world\n    objects:\n      - id: a\n        groups:\n          - bad group\n",
			wantLine: 7,
			wantPath: "layers[0].objects[0].groups[0]",
		},
		{
			name:     "slash in group",
			yaml:     "version: 1\nlayers:\n  - name: world\n    objects:\n      - id: a\n        groups:\n          - a/b\n",
			wantLine: 7,
			wantPath: "layers[0].objects[0].groups[0]",
		},
		{
			name:     "leading digit",
			yaml:     "version: 1\nlayers:\n  - name: world\n    objects:\n      - id: a\n        groups:\n          - 1enemy\n",
			wantLine: 7,
			wantPath: "layers[0].objects[0].groups[0]",
		},
		{
			name:     "leading hyphen",
			yaml:     "version: 1\nlayers:\n  - name: world\n    objects:\n      - id: a\n        groups:\n          - -enemy\n",
			wantLine: 7,
			wantPath: "layers[0].objects[0].groups[0]",
		},
		{
			name:     "bad group in override",
			yaml:     "version: 2\ninherits: base.scene.yaml\noverrides:\n  door:\n    groups:\n      - bad.group\n",
			wantLine: 6,
			wantPath: "overrides.door.groups[0]",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.ParseWith([]byte(tc.yaml), sceneformat.ParseOptions{File: "scenes/test.scene.yaml"})
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
			}
			if le.File != "scenes/test.scene.yaml" || le.Line != tc.wantLine {
				t.Fatalf("location = %s:%d, want scenes/test.scene.yaml:%d (err=%v)", le.File, le.Line, tc.wantLine, err)
			}
			if le.Field != tc.wantPath {
				t.Fatalf("field = %q, want %q", le.Field, tc.wantPath)
			}
			if le.Fix == "" {
				t.Fatal("expected non-empty fix hint")
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("expected wrapped *FieldError, got %v", err)
			}
		})
	}
}

func TestGroupsInstancedInheritedAndOverrides(t *testing.T) {
	files := fstest.MapFS{
		"scenes/enemy.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: world
    objects:
      - id: body
        name: Body
        groups: [enemies, solid]
        children:
          - id: sprite
            name: Sprite
            groups: [renderable]
`)},
		"scenes/base.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: world
    objects:
      - id: door_a
        groups: [doors, interactable]
      - id: door_b
        groups: [doors, locked]
      - id: enemy_1
        scene: scenes/enemy.scene.yaml
      - id: enemy_2
        scene: scenes/enemy.scene.yaml
        overrides:
          body:
            groups: [boss, enemies]
          sprite:
            groups: []
`)},
		"scenes/child.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
inherits: scenes/base.scene.yaml
overrides:
  door_a:
    groups: [secret_doors]
  door_b:
    groups: []
`)},
	}

	childDoc, err := sceneformat.Parse(files["scenes/child.scene.yaml"].Data)
	if err != nil {
		t.Fatalf("Parse child: %v", err)
	}
	// Verify explicit groups: [] survives Encode round trip on ObjectOverride.
	encChild, err := sceneformat.Encode(childDoc)
	if err != nil {
		t.Fatalf("Encode child: %v", err)
	}
	if !strings.Contains(string(encChild), "groups: []") {
		t.Fatalf("expected explicit groups: [] in encoded override:\n%s", encChild)
	}
	reparsedChild, err := sceneformat.Parse(encChild)
	if err != nil {
		t.Fatalf("Reparse child: %v", err)
	}
	if reparsedChild.Overrides["door_b"].Groups == nil || len(*reparsedChild.Overrides["door_b"].Groups) != 0 {
		t.Fatalf("door_b override groups = %v, want non-nil empty slice", reparsedChild.Overrides["door_b"].Groups)
	}

	// Verify Clone deep-copies Groups on ObjectDoc and ObjectOverride.
	cloned := reparsedChild.Clone()
	(*cloned.Overrides["door_a"].Groups)[0] = "mutated"
	if (*reparsedChild.Overrides["door_a"].Groups)[0] != "secret_doors" {
		t.Fatal("Clone shared ObjectOverride.Groups slice")
	}

	resolved, err := sceneformat.Resolve(reparsedChild, sceneformat.FSScenes{FS: files})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	built, err := sceneformat.Build(resolved, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	gotIDs := func(group string) []string {
		objs := built.InGroup(group)
		ids := make([]string, len(objs))
		for i, o := range objs {
			ids[i] = o.ID
		}
		return ids
	}

	if got := gotIDs("secret_doors"); !slices.Equal(got, []string{"door_a"}) {
		t.Fatalf("InGroup(secret_doors) = %v, want [door_a]", got)
	}
	if got := gotIDs("doors"); len(got) != 0 {
		t.Fatalf("InGroup(doors) = %v, want empty (door_a overridden, door_b cleared)", got)
	}
	if got := gotIDs("enemies"); !slices.Equal(got, []string{"enemy_1/body", "enemy_2/body"}) {
		t.Fatalf("InGroup(enemies) = %v, want [enemy_1/body enemy_2/body]", got)
	}
	if got := gotIDs("boss"); !slices.Equal(got, []string{"enemy_2/body"}) {
		t.Fatalf("InGroup(boss) = %v, want [enemy_2/body]", got)
	}
	if got := gotIDs("solid"); !slices.Equal(got, []string{"enemy_1/body"}) {
		t.Fatalf("InGroup(solid) = %v, want [enemy_1/body]", got)
	}
	if got := gotIDs("renderable"); !slices.Equal(got, []string{"enemy_1/sprite"}) {
		t.Fatalf("InGroup(renderable) = %v, want [enemy_1/sprite] (enemy_2/sprite cleared)", got)
	}

	// BuiltObject.Find works with local instanced IDs AND display Names!
	enemy1 := built.Object("enemy_1")
	if got := enemy1.Find("body/sprite"); got == nil || got.ID != "enemy_1/sprite" {
		t.Fatalf("enemy_1.Find(body/sprite) = %v, want enemy_1/sprite", got)
	}
	if got := enemy1.Find("Body/Sprite"); got == nil || got.ID != "enemy_1/sprite" {
		t.Fatalf("enemy_1.Find(Body/Sprite) = %v, want enemy_1/sprite", got)
	}
	if got := enemy1.Find("."); got != enemy1 {
		t.Fatalf("enemy_1.Find(.) = %v, want enemy_1", got)
	}
	if got := enemy1.Find("body/sprite/.."); got == nil || got.ID != "enemy_1/body" {
		t.Fatalf("enemy_1.Find(body/sprite/..) = %v, want enemy_1/body", got)
	}
	for _, badPath := range []string{"", "/body", "body/", "body//sprite", "missing", "body/missing", ".."} {
		if got := enemy1.Find(badPath); got != nil {
			t.Fatalf("enemy_1.Find(%q) = %v, want nil", badPath, got)
		}
	}

	// Steady-state zero allocations for BuiltScene.InGroup and BuiltObject.Find.
	inGroupAllocs := testing.AllocsPerRun(100, func() {
		objs := built.InGroup("enemies")
		if len(objs) != 2 {
			t.Fatalf("len(InGroup(enemies)) = %d, want 2", len(objs))
		}
	})
	if inGroupAllocs != 0 {
		t.Fatalf("BuiltScene.InGroup allocs = %v, want 0", inGroupAllocs)
	}
	findAllocs := testing.AllocsPerRun(100, func() {
		o := enemy1.Find("body/sprite")
		if o == nil || o.ID != "enemy_1/sprite" {
			t.Fatalf("Find returned %v", o)
		}
	})
	if findAllocs != 0 {
		t.Fatalf("BuiltObject.Find allocs = %v, want 0", findAllocs)
	}

	// SpawnEntities attaches entities.Groups and populates World.InGroup in spawn order.
	w := entities.NewWorld()
	entMap, err := sceneformat.SpawnEntities(resolved, w)
	if err != nil {
		t.Fatalf("SpawnEntities: %v", err)
	}
	var worldEnemies []entities.Entity
	w.InGroup("enemies", func(e entities.Entity) bool {
		worldEnemies = append(worldEnemies, e)
		return true
	})
	wantWorldEnemies := []entities.Entity{entMap["enemy_1/body"], entMap["enemy_2/body"]}
	if !slices.Equal(worldEnemies, wantWorldEnemies) {
		t.Fatalf("World.InGroup(enemies) = %v, want %v", worldEnemies, wantWorldEnemies)
	}
	if g, ok := entities.Get[entities.Groups](w, entMap["enemy_2/body"]); !ok || !slices.Equal(g.Names, []string{"boss", "enemies"}) {
		t.Fatalf("enemy_2/body Groups = (%+v, %v), want [boss enemies]", g, ok)
	}
	if entities.Has[entities.Groups](w, entMap["door_b"]) {
		t.Fatal("door_b cleared groups and should not carry entities.Groups")
	}

	// BuildNodes3D attaches group names as scene3d.Node tags.
	root3D := scene3d.NewNode("root")
	nodes3D, err := sceneformat.BuildNodes3D(resolved, root3D)
	if err != nil {
		t.Fatalf("BuildNodes3D: %v", err)
	}
	found3D := root3D.FindByTag("enemies")
	if len(found3D) != 2 || found3D[0] != nodes3D.Objects["enemy_1/body"] || found3D[1] != nodes3D.Objects["enemy_2/body"] {
		t.Fatalf("FindByTag(enemies) = %v, want [enemy_1/body enemy_2/body]", found3D)
	}
	if len(nodes3D.Objects["door_b"].Tags) != 0 {
		t.Fatalf("door_b 3D tags = %v, want empty", nodes3D.Objects["door_b"].Tags)
	}
}

func TestGroupsRuntimeInstantiateAndFree(t *testing.T) {
	baseDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    objects:
      - id: player
        groups: [players]
`))
	if err != nil {
		t.Fatalf("Parse base: %v", err)
	}
	prefabDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    objects:
      - id: body
        groups: [enemies]
        children:
          - id: hitbox
            groups: [hurtboxes]
`))
	if err != nil {
		t.Fatalf("Parse prefab: %v", err)
	}

	built, err := sceneformat.Build(baseDoc, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	w := entities.NewWorld()
	if _, err := sceneformat.SpawnEntities(built.Doc, w); err != nil {
		t.Fatalf("SpawnEntities: %v", err)
	}

	inst, err := built.Instantiate(prefabDoc, nil, sceneformat.InstanceOptions{
		Layer:  "world",
		Prefix: "slime_1",
		World:  w,
	})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if objs := built.InGroup("enemies"); len(objs) != 1 || objs[0].ID != "slime_1/body" {
		t.Fatalf("InGroup(enemies) after Instantiate = %v, want [slime_1/body]", objs)
	}
	if got := inst.Root.Find("body/hitbox"); got == nil || got.ID != "slime_1/hitbox" {
		t.Fatalf("inst.Root.Find(body/hitbox) = %v, want slime_1/hitbox", got)
	}
	if first, ok := w.FirstInGroup("enemies"); !ok || first != inst.Entities["slime_1/body"] {
		t.Fatalf("World.FirstInGroup(enemies) = (%v, %v), want %v", first, ok, inst.Entities["slime_1/body"])
	}

	// QueueFree hides from InGroup immediately, and FlushFree tears down both BuiltScene and World.
	built.QueueFree("slime_1")
	if objs := built.InGroup("enemies"); len(objs) != 0 {
		t.Fatalf("InGroup(enemies) during pendingFree = %v, want empty", objs)
	}
	built.FlushFree()
	if objs := built.InGroup("enemies"); len(objs) != 0 {
		t.Fatalf("InGroup(enemies) after FlushFree = %v, want empty", objs)
	}
	if _, ok := w.FirstInGroup("enemies"); ok {
		t.Fatal("World should have no enemies after FlushFree")
	}
}

func TestGroupsThreeWayMerge(t *testing.T) {
	base, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    objects:
      - id: door
        x: 10
        groups: [doors]
`))
	if err != nil {
		t.Fatalf("Parse base: %v", err)
	}
	ours := base.Clone()
	ours.Layers[0].Objects[0].Groups = []string{"doors", "interactable"}
	theirs := base.Clone()
	theirs.Layers[0].Objects[0].X = 20

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge clean: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("expected clean merge, got conflicts: %+v", res.Conflicts)
	}
	if got := res.Doc.Layers[0].Objects[0].Groups; !slices.Equal(got, []string{"doors", "interactable"}) {
		t.Fatalf("merged groups = %v, want [doors interactable]", got)
	}
	if res.Doc.Layers[0].Objects[0].X != 20 {
		t.Fatalf("merged x = %v, want 20", res.Doc.Layers[0].Objects[0].X)
	}

	// Conflicting edits on groups emit a ConflictField on "groups".
	theirsConflict := base.Clone()
	theirsConflict.Layers[0].Objects[0].Groups = []string{"doors", "locked"}
	res2, err := sceneformat.Merge(base, ours, theirsConflict)
	if err != nil {
		t.Fatalf("Merge conflict: %v", err)
	}
	if !res2.HasConflicts() || res2.Conflicts[0].Field != "groups" {
		t.Fatalf("expected conflict on field groups, got %+v", res2.Conflicts)
	}
}

func TestGroupsNestedInGroupDuringPendingFreeAndInstancePool(t *testing.T) {
	baseDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    objects:
      - id: e1
        groups: [enemies]
      - id: e2
        groups: [enemies]
      - id: e3
        groups: [enemies]
      - id: d1
        groups: [doors]
      - id: d2
        groups: [doors]
      - id: root
        children:
          - id: a
            name: Shared
            children:
              - id: leaf
                name: Leaf
          - id: b
            name: Shared
`))
	if err != nil {
		t.Fatalf("Parse base: %v", err)
	}
	built, err := sceneformat.Build(baseDoc, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// QueueFree one enemy so len(pendingFrees) > 0, then nest InGroup("enemies") and InGroup("doors").
	// Inner InGroup must never overwrite outer InGroup's slice backing array.
	built.QueueFree("e1")
	var pairs []string
	for _, en := range built.InGroup("enemies") {
		for _, dr := range built.InGroup("doors") {
			pairs = append(pairs, en.ID+":"+dr.ID)
		}
	}
	wantPairs := []string{"e2:d1", "e2:d2", "e3:d1", "e3:d2"}
	if !slices.Equal(pairs, wantPairs) {
		t.Fatalf("nested InGroup during pendingFree = %v, want %v", pairs, wantPairs)
	}
	// Querying an unaffected group ("doors") while an enemy is pendingFree still allocates 0.
	doorsAllocs := testing.AllocsPerRun(100, func() {
		if got := built.InGroup("doors"); len(got) != 2 {
			t.Fatalf("len(InGroup(doors)) = %d, want 2", len(got))
		}
	})
	if doorsAllocs != 0 {
		t.Fatalf("InGroup(doors) allocs while enemy pendingFree = %v, want 0", doorsAllocs)
	}
	built.FlushFree()

	// BuiltObject.Find edge cases: escaping above root, exact ID priority over display name, "./" segments.
	root := built.Object("root")
	if got := root.Find("./a/./leaf"); got == nil || got.ID != "leaf" {
		t.Fatalf("root.Find(./a/./leaf) = %v, want leaf", got)
	}
	if got := root.Find("a/leaf/../.."); got != root {
		t.Fatalf("root.Find(a/leaf/../..) = %v, want root", got)
	}
	if got := root.Find("a/leaf/../../.."); got != nil {
		t.Fatalf("root.Find escaping above root = %v, want nil", got)
	}
	if got := root.Find("b"); got == nil || got.ID != "b" {
		t.Fatalf("root.Find(b) = %v, want b", got)
	}
	if got := root.Find("Shared"); got == nil || got.ID != "a" {
		t.Fatalf("root.Find(Shared) = %v, want first matching child a", got)
	}

	// InstancePool spawn + free + respawn keeps BuiltScene.InGroup and World.InGroup clean.
	bulletDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    objects:
      - id: shot
        groups: [bullets]
`))
	if err != nil {
		t.Fatalf("Parse bullet: %v", err)
	}
	w := entities.NewWorld()
	pool, err := built.NewInstancePool(bulletDoc, nil, sceneformat.InstanceOptions{
		Layer:  "world",
		Prefix: "shot",
		World:  w,
	})
	if err != nil {
		t.Fatalf("NewInstancePool: %v", err)
	}
	pool.Prewarm(2)
	for range 3 {
		i1, err := pool.Spawn(1, 2)
		if err != nil {
			t.Fatalf("pool.Spawn 1: %v", err)
		}
		i2, err := pool.Spawn(3, 4)
		if err != nil {
			t.Fatalf("pool.Spawn 2: %v", err)
		}
		if got := built.InGroup("bullets"); len(got) != 2 {
			t.Fatalf("InGroup(bullets) while active = %d, want 2", len(got))
		}
		var worldCount int
		w.InGroup("bullets", func(entities.Entity) bool {
			worldCount++
			return true
		})
		if worldCount != 2 {
			t.Fatalf("World.InGroup(bullets) while active = %d, want 2", worldCount)
		}
		if !built.Free(i1.Root.ID) || !built.Free(i2.Root.ID) {
			t.Fatal("expected Free of pooled instances to return true")
		}
		if got := built.InGroup("bullets"); len(got) != 0 {
			t.Fatalf("InGroup(bullets) after Free = %v, want empty", got)
		}
		if _, ok := w.FirstInGroup("bullets"); ok {
			t.Fatal("World.FirstInGroup(bullets) should be false after Free")
		}
	}
}
