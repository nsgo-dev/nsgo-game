package sceneformat_test

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func baseLevelScene() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version:       2,
		Name:          "Level 1",
		VirtualWidth:  640,
		VirtualHeight: 360,
		Camera: &sceneformat.CameraDoc{
			X:    320,
			Y:    180,
			Zoom: sceneformat.Float32(1),
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "actors",
				Space: sceneformat.SpaceWorld,
				Order: 10,
				Objects: []sceneformat.ObjectDoc{
					{
						ID:   "knight",
						Name: "Knight",
						X:    400,
						Y:    222,
						Z:    10,
						Sprite: &sceneformat.SpriteRef{
							Atlas: "actors",
							Frame: "knight",
						},
					},
					{
						ID:     "door",
						Name:   "Door",
						Prefab: "door",
						X:      584,
						Y:      260,
						Components: map[string]any{
							"door": map[string]any{
								"locked": false,
							},
						},
					},
					{
						ID:     "slime_02",
						Prefab: "slime",
						X:      240,
						Y:      280,
						Components: map[string]any{
							"patrol": map[string]any{
								"from":  220,
								"to":    340,
								"speed": 24,
							},
						},
					},
				},
			},
		},
	}
}

func cloneDoc(t *testing.T, doc *sceneformat.SceneDoc) *sceneformat.SceneDoc {
	t.Helper()
	raw, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	cp, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return cp
}

func TestMergeMovesDifferentObjectsCleanly(t *testing.T) {
	base := baseLevelScene()
	ours := cloneDoc(t, base)
	theirs := cloneDoc(t, base)

	// Branch A moves knight and adds slime_03.
	ours.Layers[0].Objects[0].X = 420
	ours.Layers[0].Objects = append(ours.Layers[0].Objects, sceneformat.ObjectDoc{
		ID: "slime_03", X: 452, Y: 236,
	})

	// Branch B moves door and adds lever.
	theirs.Layers[0].Objects[1].X = 600
	theirs.Layers[0].Objects = append(theirs.Layers[0].Objects, sceneformat.ObjectDoc{
		ID: "lever", X: 360, Y: 238,
	})

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("expected clean merge, got conflicts: %+v", res.Conflicts)
	}
	if res.ConflictDoc("scenes/level_01.scene.yaml") != nil {
		t.Fatal("ConflictDoc must be nil on a clean merge")
	}

	objs := map[string]sceneformat.ObjectDoc{}
	for _, o := range res.Doc.Layers[0].Objects {
		objs[o.ID] = o
	}
	if objs["knight"].X != 420 {
		t.Errorf("knight.X = %v, want 420", objs["knight"].X)
	}
	if objs["door"].X != 600 {
		t.Errorf("door.X = %v, want 600", objs["door"].X)
	}
	if _, ok := objs["slime_03"]; !ok {
		t.Error("missing slime_03 from ours")
	}
	if _, ok := objs["lever"]; !ok {
		t.Error("missing lever from theirs")
	}

	// Merged result must encode canonically and round-trip cleanly.
	encoded, err := sceneformat.Encode(res.Doc)
	if err != nil {
		t.Fatalf("Encode merged: %v", err)
	}
	reparsed, err := sceneformat.Parse(encoded)
	if err != nil {
		t.Fatalf("Parse merged: %v", err)
	}
	encodedAgain, err := sceneformat.Encode(reparsed)
	if err != nil {
		t.Fatalf("re-Encode merged: %v", err)
	}
	if !bytes.Equal(encoded, encodedAgain) {
		t.Errorf("merged scene is not canonical:\n%s", encoded)
	}
}

func TestMergeDifferentFieldsOnSameObjectAndNestedMaps(t *testing.T) {
	base := baseLevelScene()
	ours := cloneDoc(t, base)
	theirs := cloneDoc(t, base)

	// Ours changes door's X, Z and adds open_sfx property.
	ours.Layers[0].Objects[1].X = 560
	ours.Layers[0].Objects[1].Z = 5
	ours.Layers[0].Objects[1].Properties = map[string]any{"open_sfx": "audio/door_creak.ogg"}
	// Ours changes slime_02 patrol speed.
	ours.Layers[0].Objects[2].Components["patrol"].(map[string]any)["speed"] = 30

	// Theirs changes door's Y, FlipX and locks it.
	theirs.Layers[0].Objects[1].Y = 270
	theirs.Layers[0].Objects[1].FlipX = true
	theirs.Layers[0].Objects[1].Components["door"].(map[string]any)["locked"] = true
	// Theirs changes slime_02 patrol end bound.
	theirs.Layers[0].Objects[2].Components["patrol"].(map[string]any)["to"] = 380

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}

	door := res.Doc.Layers[0].Objects[1]
	if door.X != 560 || door.Y != 270 || door.Z != 5 || !door.FlipX {
		t.Errorf("door fields = (x=%v,y=%v,z=%v,flipX=%v), want (560,270,5,true)", door.X, door.Y, door.Z, door.FlipX)
	}
	if door.Components["door"].(map[string]any)["locked"] != true {
		t.Errorf("door.components.door.locked = %v, want true", door.Components["door"])
	}
	if door.Properties["open_sfx"] != "audio/door_creak.ogg" {
		t.Errorf("door.properties.open_sfx = %v", door.Properties)
	}

	patrol := res.Doc.Layers[0].Objects[2].Components["patrol"].(map[string]any)
	if patrol["from"] != 220 || patrol["to"] != 380 || patrol["speed"] != 30 {
		t.Errorf("slime_02 patrol = %v, want from=220 to=380 speed=30", patrol)
	}
}

func TestMergeSameFieldConflictReportsBaseOursTheirs(t *testing.T) {
	base := baseLevelScene()
	ours := cloneDoc(t, base)
	theirs := cloneDoc(t, base)

	ours.Layers[0].Objects[1].X = 560
	theirs.Layers[0].Objects[1].X = 600

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if !res.HasConflicts() {
		t.Fatal("expected conflict")
	}
	if len(res.Conflicts) != 1 {
		t.Fatalf("got %d conflicts, want 1: %+v", len(res.Conflicts), res.Conflicts)
	}
	c := res.Conflicts[0]
	if c.Kind != sceneformat.ConflictField || c.Scope != "object" || c.Layer != "actors" || c.Object != "door" || c.Field != "x" {
		t.Errorf("conflict = %+v", c)
	}
	if c.Base != 584 || c.Ours != 560 || c.Theirs != 600 {
		t.Errorf("values = (base=%#v, ours=%#v, theirs=%#v), want (584, 560, 600)", c.Base, c.Ours, c.Theirs)
	}

	// Conflict YAML must encode deterministically and round-trip cleanly.
	cdoc := res.ConflictDoc("scenes/level_01.scene.yaml")
	raw1, err := sceneformat.EncodeConflict(cdoc)
	if err != nil {
		t.Fatalf("EncodeConflict: %v", err)
	}
	parsed, err := sceneformat.ParseConflict(raw1)
	if err != nil {
		t.Fatalf("ParseConflict: %v", err)
	}
	raw2, err := sceneformat.EncodeConflict(parsed)
	if err != nil {
		t.Fatalf("re-EncodeConflict: %v", err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Errorf("conflict YAML changed on round-trip:\n--- first ---\n%s\n--- second ---\n%s", raw1, raw2)
	}
}

func TestMergeZeroAndFalseValuesPreservedInConflict(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{ID: "hero", X: 0, Properties: map[string]any{"rate": 2.0}},
				},
			},
		},
	}
	ours := cloneDoc(t, base)
	theirs := cloneDoc(t, base)

	ours.Layers[0].Objects[0].X = 10
	theirs.Layers[0].Objects[0].X = 20
	ours.Layers[0].Objects[0].Properties["rate"] = 3.0
	theirs.Layers[0].Objects[0].Properties["rate"] = 4.0

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	raw, err := sceneformat.EncodeConflict(res.ConflictDoc("scenes/test.scene.yaml"))
	if err != nil {
		t.Fatalf("EncodeConflict: %v", err)
	}
	if !strings.Contains(string(raw), "base: 0\n") {
		t.Errorf("expected explicit base: 0 in conflict YAML:\n%s", raw)
	}
	if !strings.Contains(string(raw), "base: 2.0\n") {
		t.Errorf("expected float 2.0 preserved in conflict YAML:\n%s", raw)
	}
	parsed, err := sceneformat.ParseConflict(raw)
	if err != nil {
		t.Fatalf("ParseConflict: %v", err)
	}
	raw2, err := sceneformat.EncodeConflict(parsed)
	if err != nil {
		t.Fatalf("re-EncodeConflict: %v", err)
	}
	if !bytes.Equal(raw, raw2) {
		t.Errorf("round-trip mismatch:\n%s\nvs\n%s", raw, raw2)
	}
}

func TestMergeDeleteModifyConflictAndCleanDelete(t *testing.T) {
	base := baseLevelScene()
	ours := cloneDoc(t, base)
	theirs := cloneDoc(t, base)

	// Ours modifies slime_02 speed; theirs deletes slime_02.
	ours.Layers[0].Objects[2].Components["patrol"].(map[string]any)["speed"] = 30
	theirs.Layers[0].Objects = theirs.Layers[0].Objects[:2]

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 1 {
		t.Fatalf("got %d conflicts, want 1: %+v", len(res.Conflicts), res.Conflicts)
	}
	c := res.Conflicts[0]
	if c.Kind != sceneformat.ConflictDeleteModify || c.Object != "slime_02" || c.Theirs != nil || c.Ours == nil || c.Base == nil {
		t.Errorf("unexpected delete-modify conflict: %+v", c)
	}

	// Clean delete: ours leaves slime_02 alone and moves knight; theirs deletes slime_02.
	oursClean := cloneDoc(t, base)
	oursClean.Layers[0].Objects[0].X = 410
	resClean, err := sceneformat.Merge(base, oursClean, theirs)
	if err != nil {
		t.Fatalf("Merge clean delete: %v", err)
	}
	if resClean.HasConflicts() {
		t.Fatalf("expected clean delete merge, got %+v", resClean.Conflicts)
	}
	if len(resClean.Doc.Layers[0].Objects) != 2 {
		t.Fatalf("expected 2 surviving objects, got %d", len(resClean.Doc.Layers[0].Objects))
	}
}

func TestMergeReparentAndLayerMoveAcrossTree(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "actors",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "hero",
						X:  10,
						Children: []sceneformat.ObjectDoc{
							{ID: "sword", X: 4},
						},
					},
					{ID: "chest", X: 100},
				},
			},
			{Name: "foreground", Order: 20},
		},
	}

	// Ours moves hero (with its child sword) to layer "foreground".
	// Theirs reparents sword under chest (in actors) and changes sword.Y to 8.
	// Because sword's parent reference only changed on theirs, both moves combine cleanly!
	ours := cloneDoc(t, base)
	hero := ours.Layers[0].Objects[0]
	ours.Layers[0].Objects = ours.Layers[0].Objects[1:]
	ours.Layers[1].Objects = []sceneformat.ObjectDoc{hero}

	theirs := cloneDoc(t, base)
	sword := theirs.Layers[0].Objects[0].Children[0]
	sword.Y = 8
	theirs.Layers[0].Objects[0].Children = nil
	theirs.Layers[0].Objects[1].Children = []sceneformat.ObjectDoc{sword}

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("expected clean reparent + layer move merge, got %+v", res.Conflicts)
	}

	// Verify hero is in foreground with no children, and sword is under chest in actors with Y=8.
	actors := res.Doc.Layers[0]
	fg := res.Doc.Layers[1]
	if len(fg.Objects) != 1 || fg.Objects[0].ID != "hero" || len(fg.Objects[0].Children) != 0 {
		t.Errorf("foreground = %+v", fg.Objects)
	}
	if len(actors.Objects) != 1 || actors.Objects[0].ID != "chest" || len(actors.Objects[0].Children) != 1 {
		t.Fatalf("actors = %+v", actors.Objects)
	}
	gotSword := actors.Objects[0].Children[0]
	if gotSword.ID != "sword" || gotSword.X != 4 || gotSword.Y != 8 {
		t.Errorf("sword = %+v, want id=sword x=4 y=8", gotSword)
	}
}

func TestMergeReparentCycleIsConflict(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{ID: "a"},
					{ID: "b"},
				},
			},
		},
	}
	// Ours moves b under a.
	ours := cloneDoc(t, base)
	ours.Layers[0].Objects = []sceneformat.ObjectDoc{
		{ID: "a", Children: []sceneformat.ObjectDoc{{ID: "b"}}},
	}
	// Theirs moves a under b.
	theirs := cloneDoc(t, base)
	theirs.Layers[0].Objects = []sceneformat.ObjectDoc{
		{ID: "b", Children: []sceneformat.ObjectDoc{{ID: "a"}}},
	}

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if !res.HasConflicts() {
		t.Fatal("expected cycle conflict")
	}
	foundMove := false
	for _, c := range res.Conflicts {
		if c.Kind == sceneformat.ConflictMove && strings.Contains(c.Message, "cycle") {
			foundMove = true
		}
	}
	if !foundMove {
		t.Errorf("expected ConflictMove cycle error, got %+v", res.Conflicts)
	}
}

func TestMergeConnectionsByIdentity(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{ID: "btn1"},
					{ID: "btn2"},
					{ID: "door"},
					{ID: "lamp"},
				},
			},
		},
		Connections: []sceneformat.ConnectionDoc{
			{
				From: "btn1", Event: "pressed", To: "door", Handler: "open",
				Args: map[string]any{"speed": 1, "sound": "click"},
			},
		},
	}
	ours := cloneDoc(t, base)
	theirs := cloneDoc(t, base)

	// Ours flips Once on existing connection and adds btn2 -> lamp.
	ours.Connections[0].Once = true
	ours.Connections[0].Args["speed"] = 2
	ours.Connections = append(ours.Connections, sceneformat.ConnectionDoc{
		From: "btn2", Event: "pressed", To: "lamp", Handler: "toggle",
	})

	// Theirs changes sound arg on existing connection and adds btn1 -> lamp.
	theirs.Connections[0].Args["sound"] = "creak"
	theirs.Connections = append(theirs.Connections, sceneformat.ConnectionDoc{
		From: "btn1", Event: "pressed", To: "lamp", Handler: "on",
	})

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	if len(res.Doc.Connections) != 3 {
		t.Fatalf("got %d connections, want 3: %+v", len(res.Doc.Connections), res.Doc.Connections)
	}
	c0 := res.Doc.Connections[0]
	if !c0.Once || c0.Args["speed"] != 2 || c0.Args["sound"] != "creak" {
		t.Errorf("merged connection[0] = %+v", c0)
	}
}

func TestMergeValidationFailureBecomesConflict(t *testing.T) {
	t.Run("mesh_and_model_combined", func(t *testing.T) {
		base := &sceneformat.SceneDoc{
			Version: 2,
			Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "prop"}}}},
		}
		ours := cloneDoc(t, base)
		theirs := cloneDoc(t, base)
		ours.Layers[0].Objects[0].Mesh = sceneformat.MeshBox
		theirs.Layers[0].Objects[0].Model = "models/crate.glb"

		res, err := sceneformat.Merge(base, ours, theirs)
		if err != nil {
			t.Fatalf("Merge: %v", err)
		}
		if len(res.Conflicts) != 1 || res.Conflicts[0].Kind != sceneformat.ConflictValidation {
			t.Fatalf("expected single ConflictValidation, got %+v", res.Conflicts)
		}
	})

	t.Run("connection_to_deleted_object", func(t *testing.T) {
		base := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{
				{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "btn"}, {ID: "door"}}},
			},
		}
		ours := cloneDoc(t, base)
		theirs := cloneDoc(t, base)
		// Ours deletes door cleanly; theirs connects btn to door.
		ours.Layers[0].Objects = ours.Layers[0].Objects[:1]
		theirs.Connections = []sceneformat.ConnectionDoc{
			{From: "btn", Event: "pressed", To: "door", Handler: "open"},
		}

		res, err := sceneformat.Merge(base, ours, theirs)
		if err != nil {
			t.Fatalf("Merge: %v", err)
		}
		if len(res.Conflicts) != 1 || res.Conflicts[0].Kind != sceneformat.ConflictValidation {
			t.Fatalf("expected ConflictValidation for dangling connection, got %+v", res.Conflicts)
		}
	})

	t.Run("sheared_sprite_from_combined_transforms_merges_cleanly", func(t *testing.T) {
		base := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{
				{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{
							ID: "parent",
							Children: []sceneformat.ObjectDoc{
								{
									ID:     "child",
									Sprite: &sceneformat.SpriteRef{Atlas: "a", Frame: "f"},
								},
							},
						},
					},
				},
			},
		}
		ours := cloneDoc(t, base)
		theirs := cloneDoc(t, base)
		ours.Layers[0].Objects[0].ScaleX = sceneformat.Float32(2)
		theirs.Layers[0].Objects[0].Children[0].Rotation = 0.5

		res, err := sceneformat.Merge(base, ours, theirs)
		if err != nil {
			t.Fatalf("Merge: %v", err)
		}
		if len(res.Conflicts) != 0 {
			t.Fatalf("expected clean merge for sheared sprite, got conflicts %+v", res.Conflicts)
		}
		if got := res.Doc.Layers[0].Objects[0].EffectiveScaleX(); got != 2 {
			t.Fatalf("merged parent scaleX = %v, want 2", got)
		}
		if got := res.Doc.Layers[0].Objects[0].Children[0].Rotation; got != 0.5 {
			t.Fatalf("merged child rotation = %v, want 0.5", got)
		}
	})
}

func TestMergeNilBaseAddAdd(t *testing.T) {
	ours := &sceneformat.SceneDoc{
		Version: 2,
		Name:    "Arena",
		Layers: []sceneformat.LayerDoc{
			{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "hero", X: 10}}},
		},
	}
	theirs := &sceneformat.SceneDoc{
		Version: 2,
		Name:    "Arena",
		Layers: []sceneformat.LayerDoc{
			{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "boss", X: 200}}},
		},
	}

	res, err := sceneformat.Merge(nil, ours, theirs)
	if err != nil {
		t.Fatalf("Merge(nil, ...): %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("expected clean add/add merge of disjoint objects, got %+v", res.Conflicts)
	}
	if len(res.Doc.Layers[0].Objects) != 2 {
		t.Fatalf("expected 2 objects, got %+v", res.Doc.Layers[0].Objects)
	}

	// Conflicting same-ID object with nil base produces ConflictAddAdd.
	theirsConflict := cloneDoc(t, theirs)
	theirsConflict.Layers[0].Objects = append(theirsConflict.Layers[0].Objects, sceneformat.ObjectDoc{ID: "hero", X: 99})
	res2, err := sceneformat.Merge(nil, ours, theirsConflict)
	if err != nil {
		t.Fatalf("Merge(nil, ...): %v", err)
	}
	if len(res2.Conflicts) != 1 || res2.Conflicts[0].Kind != sceneformat.ConflictAddAdd || res2.Conflicts[0].Object != "hero" {
		t.Fatalf("expected ConflictAddAdd on hero, got %+v", res2.Conflicts)
	}
}

func TestMergeTilemapsCameraAndOverrides(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version:  2,
		Inherits: "scenes/base.scene.yaml",
		Camera: &sceneformat.CameraDoc{
			X: 10, Y: 20, Zoom: sceneformat.Float32(1),
			Bounds: &sceneformat.BoundsDoc{X: 0, Y: 0, Width: 100, Height: 100},
		},
		Tilemaps: map[string]*sceneformat.TilemapDoc{
			"ground": {Source: "maps/v1.tmj"},
		},
		LayerOverrides: map[string]sceneformat.LayerOverride{
			"bg": {Order: sceneformat.Int(1)},
		},
		Overrides: map[string]sceneformat.ObjectOverride{
			"hero": {X: sceneformat.Float32(10)},
		},
	}
	ours := cloneDoc(t, base)
	theirs := cloneDoc(t, base)

	ours.AmbientColor = "#101824cc"
	ours.Camera.X = 50
	ours.Camera.Bounds.Width = 200
	ours.Tilemaps["ground"].Source = "maps/v2.tmj"
	bgOurs := ours.LayerOverrides["bg"]
	bgOurs.Visible = sceneformat.Bool(false)
	ours.LayerOverrides["bg"] = bgOurs
	heroOurs := ours.Overrides["hero"]
	heroOurs.Y = sceneformat.Float32(30)
	ours.Overrides["hero"] = heroOurs

	theirs.Camera.Y = 60
	theirs.Camera.Bounds.Height = 150
	theirs.Tilemaps["walls"] = &sceneformat.TilemapDoc{Source: "maps/walls.tmj"}
	bgTheirs := theirs.LayerOverrides["bg"]
	bgTheirs.Order = sceneformat.Int(2)
	theirs.LayerOverrides["bg"] = bgTheirs
	heroTheirs := theirs.Overrides["hero"]
	heroTheirs.Z = sceneformat.Int(5)
	theirs.Overrides["hero"] = heroTheirs

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	if res.Doc.AmbientColor != "#101824cc" {
		t.Errorf("ambientColor = %q, want #101824cc", res.Doc.AmbientColor)
	}
	if res.Doc.Camera.X != 50 || res.Doc.Camera.Y != 60 || res.Doc.Camera.Bounds.Width != 200 || res.Doc.Camera.Bounds.Height != 150 {
		t.Errorf("camera = %+v, bounds = %+v", res.Doc.Camera, res.Doc.Camera.Bounds)
	}
	if res.Doc.Tilemaps["ground"].Source != "maps/v2.tmj" || res.Doc.Tilemaps["walls"].Source != "maps/walls.tmj" {
		t.Errorf("tilemaps = %+v", res.Doc.Tilemaps)
	}
	if *res.Doc.LayerOverrides["bg"].Order != 2 || *res.Doc.LayerOverrides["bg"].Visible != false {
		t.Errorf("layerOverrides = %+v", res.Doc.LayerOverrides["bg"])
	}
	if *res.Doc.Overrides["hero"].Y != 30 || *res.Doc.Overrides["hero"].Z != 5 {
		t.Errorf("overrides = %+v", res.Doc.Overrides["hero"])
	}
}

func TestMergeInvalidInputsReturnError(t *testing.T) {
	valid := baseLevelScene()
	invalid := &sceneformat.SceneDoc{Version: 99}
	if _, err := sceneformat.Merge(nil, nil, valid); err == nil {
		t.Error("expected error for nil ours")
	}
	if _, err := sceneformat.Merge(nil, valid, nil); err == nil {
		t.Error("expected error for nil theirs")
	}
	if _, err := sceneformat.Merge(invalid, valid, valid); err == nil {
		t.Error("expected error for invalid base")
	}
	if _, err := sceneformat.Merge(valid, invalid, valid); err == nil {
		t.Error("expected error for invalid ours")
	}
	if _, err := sceneformat.Merge(valid, valid, invalid); err == nil {
		t.Error("expected error for invalid theirs")
	}
}

// TestMergeMeshOccluderFields merges a mesh occluder's model and node edited on different sides, and reports both sides naming different nodes as a conflict.
func TestMergeMeshOccluderFields(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID:       "tower",
				Model:    "models/tower.glb",
				Occluder: &sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh, Node: "Occluder"},
			}},
		}},
	}
	ours := cloneDoc(t, base)
	ours.Layers[0].Objects[0].Occluder.Model = "models/tower_occluder.glb"
	theirs := cloneDoc(t, base)
	theirs.Layers[0].Objects[0].Occluder.DoubleSided = true
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("expected clean merge, got conflicts: %+v", res.Conflicts)
	}
	want := sceneformat.OccluderDoc{Mode: sceneformat.OccluderMesh, Model: "models/tower_occluder.glb", Node: "Occluder", DoubleSided: true}
	if got := res.Doc.Layers[0].Objects[0].Occluder; got == nil || *got != want {
		t.Fatalf("merged occluder = %+v, want %+v", got, want)
	}

	ours = cloneDoc(t, base)
	ours.Layers[0].Objects[0].Occluder.Node = "ProxyA"
	theirs = cloneDoc(t, base)
	theirs.Layers[0].Objects[0].Occluder.Node = "ProxyB"
	res, err = sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 1 || !strings.HasSuffix(res.Conflicts[0].Field, "occluder.node") {
		t.Fatalf("conflicts = %+v, want one on occluder.node", res.Conflicts)
	}
}

// TestMergeCoversAllDocumentFields guards against new fields being added to
// SceneDoc or its sub-structs without updating Merge.
func TestMergeCoversAllDocumentFields(t *testing.T) {
	wantCounts := map[reflect.Type]int{
		reflect.TypeFor[sceneformat.SceneDoc]():                  26,
		reflect.TypeFor[sceneformat.RenderDoc]():                 4,
		reflect.TypeFor[sceneformat.Physics3DDoc]():              4,
		reflect.TypeFor[sceneformat.CameraDoc]():                 7,
		reflect.TypeFor[sceneformat.CameraFollowDoc]():           11,
		reflect.TypeFor[sceneformat.CameraDeadZoneDoc]():         4,
		reflect.TypeFor[sceneformat.CameraShakeDoc]():            5,
		reflect.TypeFor[sceneformat.BoundsDoc]():                 4,
		reflect.TypeFor[sceneformat.EnvironmentDoc]():            18,
		reflect.TypeFor[sceneformat.HemisphereDoc]():             6,
		reflect.TypeFor[sceneformat.GlowDoc]():                   5,
		reflect.TypeFor[sceneformat.LensDoc]():                   4,
		reflect.TypeFor[sceneformat.LensDistortionDoc]():         3,
		reflect.TypeFor[sceneformat.LensVignetteDoc]():           4,
		reflect.TypeFor[sceneformat.FilmGrainDoc]():              3,
		reflect.TypeFor[sceneformat.ScreenEffectDoc]():           2,
		reflect.TypeFor[sceneformat.SkyDoc]():                    14,
		reflect.TypeFor[sceneformat.SkyAtmosphereDoc]():          9,
		reflect.TypeFor[sceneformat.GroundProjectionDoc]():       3,
		reflect.TypeFor[sceneformat.FogDoc]():                    10,
		reflect.TypeFor[sceneformat.LayerDoc]():                  32,
		reflect.TypeFor[sceneformat.TilemapDoc]():                18,
		reflect.TypeFor[sceneformat.TileLayerDoc]():              4,
		reflect.TypeFor[sceneformat.ObjectDoc]():                 100,
		reflect.TypeFor[sceneformat.NodeMasksDoc]():              2,
		reflect.TypeFor[sceneformat.ScriptDoc]():                 3,
		reflect.TypeFor[sceneformat.CanvasGroupDoc]():            7,
		reflect.TypeFor[sceneformat.BackBufferCopyDoc]():         4,
		reflect.TypeFor[sceneformat.Graphics2DDoc]():             4,
		reflect.TypeFor[sceneformat.Graphics2DShapeDoc]():        21,
		reflect.TypeFor[sceneformat.Graphics2DSubpathDoc]():      17,
		reflect.TypeFor[sceneformat.Graphics2DFillDoc]():         4,
		reflect.TypeFor[sceneformat.Graphics2DStrokeDoc]():       9,
		reflect.TypeFor[sceneformat.Graphics2DGradientDoc]():     9,
		reflect.TypeFor[sceneformat.Graphics2DGradientStopDoc](): 2,
		reflect.TypeFor[sceneformat.TransformLimit]():            2,
		reflect.TypeFor[sceneformat.SkinDoc]():                   3,
		reflect.TypeFor[sceneformat.OccluderDoc]():               6,
		reflect.TypeFor[sceneformat.SpriteRef]():                 3,
		reflect.TypeFor[sceneformat.ParticlesRef]():              9,
		reflect.TypeFor[sceneformat.Particles3DRef]():            9,
		reflect.TypeFor[sceneformat.ParticlesCollisionRef]():     1,
		reflect.TypeFor[sceneformat.ParticlesAttach2D]():         2,
		reflect.TypeFor[sceneformat.ParticlesFollowDoc]():        3,
		reflect.TypeFor[sceneformat.LightDoc]():                  24,
		reflect.TypeFor[sceneformat.Camera3DDoc]():               21,
		reflect.TypeFor[sceneformat.ReflectionProbeDoc]():        11,
		reflect.TypeFor[sceneformat.PlanarReflectionProbeDoc]():  11,
		reflect.TypeFor[sceneformat.LightProbeGridDoc]():         5,
		reflect.TypeFor[sceneformat.FogVolumeDoc]():              11,
		reflect.TypeFor[sceneformat.FogVolumeGridDoc]():          5,
		reflect.TypeFor[sceneformat.FogVolumeFireDoc]():          3,
		reflect.TypeFor[sceneformat.SmokeDomainDoc]():            16,
		reflect.TypeFor[sceneformat.SmokeFireDoc]():              6,
		reflect.TypeFor[sceneformat.SmokeSourceDoc]():            10,
		reflect.TypeFor[sceneformat.LiquidDomainDoc]():           18,
		reflect.TypeFor[sceneformat.LiquidBoundariesDoc]():       6,
		reflect.TypeFor[sceneformat.LiquidWhitewaterDoc]():       8,
		reflect.TypeFor[sceneformat.LiquidSourceDoc]():           6,
		reflect.TypeFor[sceneformat.SoftBody3DDoc]():             22,
		reflect.TypeFor[sceneformat.LayerOverride]():             30,
		reflect.TypeFor[sceneformat.ObjectOverride]():            96,
		reflect.TypeFor[sceneformat.ShaderParamsDoc]():           6,
		reflect.TypeFor[sceneformat.ConnectionDoc]():             7,
		reflect.TypeFor[sceneformat.DataLayerDoc]():              5,
	}
	for typ, want := range wantCounts {
		if got := typ.NumField(); got != want {
			t.Errorf("%s has %d fields, Merge was written for %d; update merge.go and this test", typ.Name(), got, want)
		}
	}
}

func TestMergeScene3DLightsEnvironmentAndCameras(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version:  sceneformat.CurrentVersion,
		Inherits: "scenes/base3d.scene.yaml",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyGradient, Zenith: "#203050", Horizon: "#708090", Ground: "#181818"},
			AmbientColor:     "#ffffff",
			AmbientIntensity: sceneformat.Float32(0.25),
			Fog:              &sceneformat.FogDoc{Mode: sceneformat.FogLinear, Color: "#8090a8", Start: 10, End: 80},
			Tonemapping:      sceneformat.TonemapNone,
			Exposure:         sceneformat.Float32(1.0),
		},
		Overrides: map[string]sceneformat.ObjectOverride{
			"lamp": {
				Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Color: "#ffffff", Intensity: sceneformat.Float32(2), Range: 10},
			},
			"cam_ov": {
				Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, FOV: sceneformat.Float32(60), Far: sceneformat.Float32(200)},
			},
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "spot",
					Light: &sceneformat.LightDoc{
						Kind:      sceneformat.LightSpot,
						Color:     "#ffeecc",
						Intensity: sceneformat.Float32(4),
						Range:     15,
						InnerCone: 15,
						OuterCone: sceneformat.Float32(35),
					},
				},
				{
					ID: "cam1",
					Camera: &sceneformat.Camera3DDoc{
						Projection: sceneformat.ProjectionPerspective,
						FOV:        sceneformat.Float32(60),
						Near:       sceneformat.Float32(0.1),
						Far:        sceneformat.Float32(500),
					},
				},
				{
					ID: "cam2",
					Camera: &sceneformat.Camera3DDoc{
						Projection:  sceneformat.ProjectionOrthographic,
						OrthoHeight: sceneformat.Float32(12),
						Near:        sceneformat.Float32(-10),
						Far:         sceneformat.Float32(200),
					},
				},
			},
		}},
	}

	ours := cloneDoc(t, base)
	theirs := cloneDoc(t, base)

	// Disjoint edits to Environment, Light, Camera, and Overrides combine cleanly.
	ours.Environment.Sky.Zenith = "#102040"
	ours.Environment.Exposure = sceneformat.Float32(1.3)
	ours.Layers[0].Objects[0].Light.Intensity = sceneformat.Float32(6)
	ours.Layers[0].Objects[1].Camera.FOV = sceneformat.Float32(50)
	ours.Layers[0].Objects[1].Camera.ShiftX = sceneformat.Float32(-0.1)
	lampOurs := ours.Overrides["lamp"]
	lampOurs.Light.Range = 20
	ours.Overrides["lamp"] = lampOurs
	camOvOurs := ours.Overrides["cam_ov"]
	camOvOurs.Camera.FOV = sceneformat.Float32(75)
	ours.Overrides["cam_ov"] = camOvOurs

	theirs.Environment.Fog.End = 120
	theirs.Environment.Tonemapping = sceneformat.TonemapACES
	theirs.Layers[0].Objects[0].Light.Range = 25
	theirs.Layers[0].Objects[0].Light.Shadows = true
	theirs.Layers[0].Objects[1].Camera.Far = sceneformat.Float32(800)
	theirs.Layers[0].Objects[1].Camera.ShiftY = sceneformat.Float32(0.25)
	lampTheirs := theirs.Overrides["lamp"]
	lampTheirs.Light.Color = "#ffd0a0"
	theirs.Overrides["lamp"] = lampTheirs
	camOvTheirs := theirs.Overrides["cam_ov"]
	camOvTheirs.Camera.Far = sceneformat.Float32(400)
	theirs.Overrides["cam_ov"] = camOvTheirs

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	if res.Doc.Environment.Sky.Zenith != "#102040" || *res.Doc.Environment.Exposure != 1.3 ||
		res.Doc.Environment.Fog.End != 120 || res.Doc.Environment.Tonemapping != sceneformat.TonemapACES {
		t.Errorf("merged environment mismatch: %+v sky=%+v fog=%+v", res.Doc.Environment, res.Doc.Environment.Sky, res.Doc.Environment.Fog)
	}
	gotLight := res.Doc.Layers[0].Objects[0].Light
	if *gotLight.Intensity != 6 || gotLight.Range != 25 || !gotLight.Shadows {
		t.Errorf("merged spot light mismatch: %+v", gotLight)
	}
	gotCam := res.Doc.Layers[0].Objects[1].Camera
	if *gotCam.FOV != 50 || *gotCam.Far != 800 || gotCam.EffectiveShiftX() != -0.1 || gotCam.EffectiveShiftY() != 0.25 {
		t.Errorf("merged camera mismatch: %+v", gotCam)
	}
	if res.Doc.Overrides["lamp"].Light.Range != 20 || res.Doc.Overrides["lamp"].Light.Color != "#ffd0a0" {
		t.Errorf("merged light override mismatch: %+v", res.Doc.Overrides["lamp"].Light)
	}
	if *res.Doc.Overrides["cam_ov"].Camera.FOV != 75 || *res.Doc.Overrides["cam_ov"].Camera.Far != 400 {
		t.Errorf("merged camera override mismatch: %+v", res.Doc.Overrides["cam_ov"].Camera)
	}

	// Conflicting light kind + conflicting sky kind produce ConflictField.
	oursC := cloneDoc(t, base)
	theirsC := cloneDoc(t, base)
	oursC.Environment.Sky = &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#112233"}
	theirsC.Environment.Sky = &sceneformat.SkyDoc{Kind: sceneformat.SkyHDR, HDR: "env/noon.hdr"}
	oursC.Layers[0].Objects[0].Light = &sceneformat.LightDoc{Kind: sceneformat.LightDirectional}
	theirsC.Layers[0].Objects[0].Light = &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Range: 12}
	resC, err := sceneformat.Merge(base, oursC, theirsC)
	if err != nil {
		t.Fatalf("Merge conflicts: %v", err)
	}
	if len(resC.Conflicts) != 2 {
		t.Fatalf("expected 2 conflicts (sky kind + light kind), got %+v", resC.Conflicts)
	}

	// Two branches setting current: true on different cameras triggers ConflictValidation.
	oursCur := cloneDoc(t, base)
	theirsCur := cloneDoc(t, base)
	oursCur.Layers[0].Objects[1].Camera.Current = true
	theirsCur.Layers[0].Objects[2].Camera.Current = true
	resCur, err := sceneformat.Merge(base, oursCur, theirsCur)
	if err != nil {
		t.Fatalf("Merge dual current camera: %v", err)
	}
	if len(resCur.Conflicts) != 1 || resCur.Conflicts[0].Kind != sceneformat.ConflictValidation {
		t.Fatalf("expected ConflictValidation for two current cameras, got %+v", resCur.Conflicts)
	}
}

func TestMergeVersionMonotonic(t *testing.T) {
	t.Run("base_v1_ours_v2_theirs_v4_independent_edits", func(t *testing.T) {
		base := &sceneformat.SceneDoc{
			Version: 1,
			Layers: []sceneformat.LayerDoc{
				{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "a", X: 0, Y: 0},
						{ID: "b", X: 10, Y: 20},
					},
				},
			},
		}
		ours := cloneDoc(t, base)
		ours.Version = 2
		ours.Layers[0].Objects[0].X = 5
		ours.Layers[0].Objects[1].Model = "models/crate.glb"

		theirs := cloneDoc(t, base)
		theirs.Version = 4
		theirs.Layers[0].Objects[0].Y = 7
		theirs.Layers[0].ParallaxX = sceneformat.Float32(0.5)
		theirs.Environment = &sceneformat.EnvironmentDoc{
			Tonemapping: sceneformat.TonemapACES,
		}

		res, err := sceneformat.Merge(base, ours, theirs)
		if err != nil {
			t.Fatalf("Merge: %v", err)
		}
		if res.HasConflicts() {
			t.Fatalf("expected clean merge, got conflicts: %+v", res.Conflicts)
		}
		if res.Doc.Version != 4 {
			t.Fatalf("merged version = %d, want 4", res.Doc.Version)
		}
		if err := sceneformat.Validate(res.Doc); err != nil {
			t.Fatalf("Validate(merged): %v", err)
		}
		if got := res.Doc.Layers[0].Objects[0]; got.X != 5 || got.Y != 7 {
			t.Errorf("object a = (%v, %v), want (5, 7)", got.X, got.Y)
		}
		if got := res.Doc.Layers[0].Objects[1].Model; got != "models/crate.glb" {
			t.Errorf("object b model = %q, want models/crate.glb", got)
		}
		if res.Doc.Layers[0].ParallaxX == nil || *res.Doc.Layers[0].ParallaxX != 0.5 {
			t.Errorf("layer parallaxX = %v, want 0.5", res.Doc.Layers[0].ParallaxX)
		}
		if res.Doc.Environment == nil || res.Doc.Environment.Tonemapping != sceneformat.TonemapACES {
			t.Errorf("environment = %+v, want tonemapping=aces", res.Doc.Environment)
		}
		encoded, err := sceneformat.Encode(res.Doc)
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
		if !strings.HasPrefix(string(encoded), sceneformat.SchemaCommentV4+"\n") {
			t.Errorf("encoded scene missing v4 schema header:\n%s", encoded)
		}
	})

	t.Run("base_v1_ours_v4_theirs_v2_symmetric", func(t *testing.T) {
		base := &sceneformat.SceneDoc{
			Version: 1,
			Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "a"}}}},
		}
		ours := cloneDoc(t, base)
		ours.Version = 4
		ours.Layers[0].Objects[0].X = 5
		ours.Environment = &sceneformat.EnvironmentDoc{Tonemapping: sceneformat.TonemapACES}

		theirs := cloneDoc(t, base)
		theirs.Version = 2
		theirs.Layers[0].Objects[0].Y = 7

		res, err := sceneformat.Merge(base, ours, theirs)
		if err != nil {
			t.Fatalf("Merge: %v", err)
		}
		if res.HasConflicts() {
			t.Fatalf("expected clean merge, got conflicts: %+v", res.Conflicts)
		}
		if res.Doc.Version != 4 {
			t.Fatalf("merged version = %d, want 4", res.Doc.Version)
		}
		if got := res.Doc.Layers[0].Objects[0]; got.X != 5 || got.Y != 7 {
			t.Errorf("object a = (%v, %v), want (5, 7)", got.X, got.Y)
		}
	})

	t.Run("add_add_nil_base_different_versions", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			oursVer   int
			theirsVer int
			wantVer   int
		}{
			{name: "1_and_4", oursVer: 1, theirsVer: 4, wantVer: 4},
			{name: "4_and_1", oursVer: 4, theirsVer: 1, wantVer: 4},
			{name: "2_and_3", oursVer: 2, theirsVer: 3, wantVer: 3},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ours := &sceneformat.SceneDoc{
					Version: tc.oursVer,
					Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "a", X: 1}}}},
				}
				theirs := &sceneformat.SceneDoc{
					Version: tc.theirsVer,
					Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "b", X: 2}}}},
				}
				res, err := sceneformat.Merge(nil, ours, theirs)
				if err != nil {
					t.Fatalf("Merge(nil, ...): %v", err)
				}
				if res.HasConflicts() {
					t.Fatalf("expected clean add/add merge, got conflicts: %+v", res.Conflicts)
				}
				if res.Doc.Version != tc.wantVer {
					t.Fatalf("merged version = %d, want %d", res.Doc.Version, tc.wantVer)
				}
				if len(res.Doc.Layers[0].Objects) != 2 {
					t.Fatalf("got %d objects, want 2", len(res.Doc.Layers[0].Objects))
				}
			})
		}
	})

	t.Run("equal_versions_unchanged", func(t *testing.T) {
		for ver := sceneformat.MinVersion; ver <= sceneformat.CurrentVersion; ver++ {
			base := &sceneformat.SceneDoc{
				Version: ver,
				Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "a"}}}},
			}
			ours := cloneDoc(t, base)
			ours.Layers[0].Objects[0].X = 3
			theirs := cloneDoc(t, base)
			theirs.Layers[0].Objects[0].Y = 4

			res, err := sceneformat.Merge(base, ours, theirs)
			if err != nil {
				t.Fatalf("v%d Merge: %v", ver, err)
			}
			if res.HasConflicts() {
				t.Fatalf("v%d unexpected conflicts: %+v", ver, res.Conflicts)
			}
			if res.Doc.Version != ver {
				t.Errorf("v%d merged version = %d, want %d", ver, res.Doc.Version, ver)
			}
			for _, item := range res.Merged {
				if item.Scope == "scene" {
					t.Errorf("v%d unexpected scene MergedItem when version stayed unchanged: %+v", ver, item)
				}
			}
		}
	})

	t.Run("one_sided_upgrades_and_never_below_base", func(t *testing.T) {
		cases := []struct {
			name          string
			base          int
			ours          int
			theirs        int
			wantVer       int
			wantSceneSide string
		}{
			{name: "ours_upgrades_1_to_2", base: 1, ours: 2, theirs: 1, wantVer: 2, wantSceneSide: "ours"},
			{name: "theirs_upgrades_1_to_4", base: 1, ours: 1, theirs: 4, wantVer: 4, wantSceneSide: "theirs"},
			{name: "both_upgrade_same_1_to_3", base: 1, ours: 3, theirs: 3, wantVer: 3, wantSceneSide: "both"},
			{name: "both_upgrade_different_1_2_4", base: 1, ours: 2, theirs: 4, wantVer: 4, wantSceneSide: "both"},
			{name: "ours_downgrades_below_base", base: 3, ours: 2, theirs: 3, wantVer: 3, wantSceneSide: ""},
			{name: "both_downgrade_below_base", base: 3, ours: 1, theirs: 2, wantVer: 3, wantSceneSide: ""},
			{name: "ours_downgrades_theirs_upgrades", base: 3, ours: 2, theirs: 4, wantVer: 4, wantSceneSide: "theirs"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				base := &sceneformat.SceneDoc{Version: tc.base}
				ours := &sceneformat.SceneDoc{Version: tc.ours}
				theirs := &sceneformat.SceneDoc{Version: tc.theirs}

				res, err := sceneformat.Merge(base, ours, theirs)
				if err != nil {
					t.Fatalf("Merge: %v", err)
				}
				if res.HasConflicts() {
					t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
				}
				if res.Doc.Version != tc.wantVer {
					t.Errorf("version = %d, want %d", res.Doc.Version, tc.wantVer)
				}
				gotSide := ""
				for _, item := range res.Merged {
					if item.Scope == "scene" {
						gotSide = item.Side
					}
				}
				if gotSide != tc.wantSceneSide {
					t.Errorf("scene merged side = %q, want %q (merged=%+v)", gotSide, tc.wantSceneSide, res.Merged)
				}
			})
		}
	})

	t.Run("validation_failure_still_reported_with_version_upgrade", func(t *testing.T) {
		base := &sceneformat.SceneDoc{
			Version: 1,
			Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "prop"}}}},
		}
		ours := cloneDoc(t, base)
		ours.Version = 2
		ours.Layers[0].Objects[0].Model = "models/crate.glb"

		theirs := cloneDoc(t, base)
		theirs.Version = 4
		theirs.Layers[0].Objects[0].Mesh = sceneformat.MeshBox
		theirs.Environment = &sceneformat.EnvironmentDoc{Tonemapping: sceneformat.TonemapACES}

		res, err := sceneformat.Merge(base, ours, theirs)
		if err != nil {
			t.Fatalf("Merge: %v", err)
		}
		if res.Doc.Version != 4 {
			t.Errorf("merged version = %d, want 4", res.Doc.Version)
		}
		if len(res.Conflicts) != 1 || res.Conflicts[0].Kind != sceneformat.ConflictValidation {
			t.Fatalf("expected single ConflictValidation (no version conflict), got %+v", res.Conflicts)
		}
	})

	t.Run("unsupported_versions_return_error", func(t *testing.T) {
		valid := &sceneformat.SceneDoc{Version: 2}
		for _, badVer := range []int{-1, 0, sceneformat.CurrentVersion + 1} {
			bad := &sceneformat.SceneDoc{Version: badVer}
			if _, err := sceneformat.Merge(bad, valid, valid); err == nil {
				t.Errorf("expected error for invalid base version %d", badVer)
			}
			if _, err := sceneformat.Merge(valid, bad, valid); err == nil {
				t.Errorf("expected error for invalid ours version %d", badVer)
			}
			if _, err := sceneformat.Merge(valid, valid, bad); err == nil {
				t.Errorf("expected error for invalid theirs version %d", badVer)
			}
		}
	})
}

// TestMergeSkyAtmosphere merges edits to different atmosphere fields of a physical sky and reports edits to the same one as a conflict on its field.
func TestMergeSkyAtmosphere(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{Kind: sceneformat.SkyPhysical, Atmosphere: &sceneformat.SkyAtmosphereDoc{PlanetRadius: sceneformat.Float32(1e6)}},
		},
	}
	ours := cloneDoc(t, base)
	theirs := cloneDoc(t, base)
	ours.Environment.Sky.Atmosphere.ObserverAltitude = sceneformat.Float32(5e4)
	theirs.Environment.Sky.Atmosphere.MieG = sceneformat.Float32(0)
	theirs.Environment.Sky.Atmosphere.OzoneAbsorption = &[3]float32{6.5e-7, 1.881e-6, 8.5e-8}
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	a := res.Doc.Environment.Sky.Atmosphere
	if a == nil || a.PlanetRadius == nil || *a.PlanetRadius != 1e6 || a.ObserverAltitude == nil || *a.ObserverAltitude != 5e4 || a.MieG == nil || *a.MieG != 0 || a.OzoneAbsorption == nil {
		t.Fatalf("merged atmosphere = %+v", a)
	}

	ours.Environment.Sky.Atmosphere.PlanetRadius = sceneformat.Float32(2e6)
	theirs.Environment.Sky.Atmosphere.PlanetRadius = sceneformat.Float32(3e6)
	res, err = sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 1 || res.Conflicts[0].Field != "environment.sky.atmosphere.planetRadius" {
		t.Fatalf("conflicts = %+v, want one on environment.sky.atmosphere.planetRadius", res.Conflicts)
	}

	// Deleting the atmosphere on one side while the other edits it is a delete/modify conflict.
	ours.Environment.Sky.Atmosphere = nil
	res, err = sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 1 || res.Conflicts[0].Field != "environment.sky.atmosphere" || res.Conflicts[0].Kind != sceneformat.ConflictDeleteModify {
		t.Fatalf("conflicts = %+v, want a delete/modify conflict on environment.sky.atmosphere", res.Conflicts)
	}
}

// TestMergeKeepsSkyLightingCSGAndSoundFields merges disjoint edits to the sky, post-processing, light, camera, CSG, sound and lightmap fields added after Merge was written, which Merge used to drop silently.
func TestMergeKeepsSkyLightingCSGAndSoundFields(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version:  sceneformat.CurrentVersion,
		Inherits: "scenes/base3d.scene.yaml",
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{Kind: sceneformat.SkyProcedural},
		},
		Overrides: map[string]sceneformat.ObjectOverride{
			"door": {Lightmap: &sceneformat.LightmapDoc{Static: true}},
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "sun", Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional}},
				{ID: "cam", Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective}},
				{ID: "wall", CSG: &sceneformat.CSGDoc{Shape: "box", Size: [3]float32{1, 1, 1}}},
				{ID: "hum"},
			},
		}},
	}
	ours := cloneDoc(t, base)
	theirs := cloneDoc(t, base)

	ours.Lightmaps = "scenes/base3d.lightmaps.yaml"
	ours.Environment.Sky.Rotation = [3]float32{0, 90, 0}
	ours.Environment.Glow = &sceneformat.GlowDoc{Intensity: sceneformat.Float32(0.5)}
	ours.Layers[0].Objects[0].Light.Bake = "static"
	ours.Layers[0].Objects[1].Camera.DOF = &sceneformat.DOFDoc{FocusDistance: 4}
	ours.Layers[0].Objects[1].Camera.Panorama = &sceneformat.PanoramaDoc{Kind: "equirectangular"}
	ours.Layers[0].Objects[3].Sound = &sceneformat.SoundEmitterDoc{Sound: "sfx/hum.ogg", Loop: true}

	theirs.Environment.Sky.Update = "incremental"
	theirs.Environment.Antialiasing = "fxaa"
	theirs.Layers[0].Objects[0].Light.Shadow = sceneformat.ShadowSettings{Bias: 0.01}
	theirs.Layers[0].Objects[1].Camera.MotionBlur = &sceneformat.MotionBlurDoc{Shutter: 0.5}
	theirs.Layers[0].Objects[2].CSG.Size = [3]float32{2, 1, 1}
	theirs.Layers[0].Objects[3].Lightmap = &sceneformat.LightmapDoc{Static: true}
	door := theirs.Overrides["door"]
	door.SoundZone = &sceneformat.SoundZoneDoc{Bus: "cave"}
	theirs.Overrides["door"] = door

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	if res.Doc.Lightmaps != "scenes/base3d.lightmaps.yaml" {
		t.Errorf("merged lightmaps = %q, want scenes/base3d.lightmaps.yaml", res.Doc.Lightmaps)
	}
	env := res.Doc.Environment
	if env.Sky.Rotation != [3]float32{0, 90, 0} || env.Sky.Update != "incremental" || env.Glow == nil || env.Glow.Intensity == nil || *env.Glow.Intensity != 0.5 || env.Antialiasing != "fxaa" {
		t.Errorf("merged environment = %+v, sky %+v", env, env.Sky)
	}
	objs := res.Doc.Layers[0].Objects
	if l := objs[0].Light; l.Bake != "static" || l.Shadow.Bias != 0.01 {
		t.Errorf("merged light = %+v", l)
	}
	if c := objs[1].Camera; c.Panorama == nil || c.Panorama.Kind != "equirectangular" || c.MotionBlur == nil || c.MotionBlur.Shutter != 0.5 {
		t.Errorf("merged camera panorama = %+v, motion blur %+v", c.Panorama, c.MotionBlur)
	}
	if c := objs[1].Camera; c.DOF == nil || c.DOF.FocusDistance != 4 {
		t.Errorf("merged camera = %+v", c)
	}
	if c := objs[2].CSG; c == nil || c.Size != [3]float32{2, 1, 1} {
		t.Errorf("merged csg = %+v", c)
	}
	if o := objs[3]; o.Sound == nil || o.Sound.Sound != "sfx/hum.ogg" || o.Lightmap == nil || !o.Lightmap.Static {
		t.Errorf("merged sound object = %+v", o)
	}
	if ov := res.Doc.Overrides["door"]; ov.Lightmap == nil || !ov.Lightmap.Static || ov.SoundZone == nil || ov.SoundZone.Bus != "cave" {
		t.Errorf("merged override = %+v", ov)
	}
}

func TestMergeLightMaskFields(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version:  sceneformat.CurrentVersion,
		Inherits: "scenes/base.scene.yaml",
		LayerOverrides: map[string]sceneformat.LayerOverride{
			"bg": {Order: sceneformat.Int(0)},
		},
		Overrides: map[string]sceneformat.ObjectOverride{
			"lamp": {X: sceneformat.Float32(10)},
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "hero"},
					{ID: "rune"},
				},
			},
		},
	}

	ours := cloneDoc(t, base)
	theirs := cloneDoc(t, base)

	ours.Layers[0].LightMask = sceneformat.Uint32(3)
	lo := ours.LayerOverrides["bg"]
	lo.LightMask = sceneformat.Uint32(0)
	ours.LayerOverrides["bg"] = lo

	theirs.Layers[0].Objects[0].LightMask = sceneformat.Uint32(2)
	ov := theirs.Overrides["lamp"]
	ov.LightMask = sceneformat.Uint32(4)
	theirs.Overrides["lamp"] = ov

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	if res.Doc.Layers[0].LightMask == nil || *res.Doc.Layers[0].LightMask != 3 {
		t.Errorf("merged layer lightMask = %v, want 3", res.Doc.Layers[0].LightMask)
	}
	if got := res.Doc.LayerOverrides["bg"].LightMask; got == nil || *got != 0 {
		t.Errorf("merged layerOverride lightMask = %v, want 0", got)
	}
	if got := res.Doc.Layers[0].Objects[0].LightMask; got == nil || *got != 2 {
		t.Errorf("merged object lightMask = %v, want 2", got)
	}
	if got := res.Doc.Overrides["lamp"].LightMask; got == nil || *got != 4 {
		t.Errorf("merged objectOverride lightMask = %v, want 4", got)
	}

	// Conflicting edits on object lightMask produce ConflictField.
	oursConflict := cloneDoc(t, base)
	theirsConflict := cloneDoc(t, base)
	oursConflict.Layers[0].Objects[1].LightMask = sceneformat.Uint32(1)
	theirsConflict.Layers[0].Objects[1].LightMask = sceneformat.Uint32(2)
	resConflict, err := sceneformat.Merge(base, oursConflict, theirsConflict)
	if err != nil {
		t.Fatalf("Merge conflict case: %v", err)
	}
	if len(resConflict.Conflicts) != 1 || resConflict.Conflicts[0].Field != "lightMask" {
		t.Fatalf("expected 1 lightMask conflict, got %+v", resConflict.Conflicts)
	}
}

func TestMergeGlowFieldLevel(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{
			Glow: &sceneformat.GlowDoc{
				Intensity: sceneformat.Float32(0.6),
				Threshold: sceneformat.Float32(0.8),
				SoftKnee:  sceneformat.Float32(0.5),
				Radius:    2,
				HalfRes:   true,
			},
		},
	}
	ours := cloneDoc(t, base)
	theirs := cloneDoc(t, base)
	ours.Environment.Glow.Intensity = sceneformat.Float32(1.2)
	theirs.Environment.Glow.Threshold = sceneformat.Float32(1.5)
	theirs.Environment.Glow.Radius = 3

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	g := res.Doc.Environment.Glow
	if g == nil || g.Intensity == nil || *g.Intensity != 1.2 || g.Threshold == nil || *g.Threshold != 1.5 || g.SoftKnee == nil || *g.SoftKnee != 0.5 || g.Radius != 3 || !g.HalfRes {
		t.Fatalf("merged glow = %+v, want intensity=1.2 threshold=1.5 softKnee=0.5 radius=3 halfRes=true", g)
	}
}

func TestMergeHemisphereAndAreaLightUpgrades(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{
			Hemisphere: &sceneformat.HemisphereDoc{
				SkyColor:    "#88bbff",
				GroundColor: "#332211",
				Intensity:   sceneformat.Float32(0.5),
			},
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "hemi",
					Light: &sceneformat.LightDoc{
						Kind:        sceneformat.LightHemisphere,
						Color:       "#aaccff",
						GroundColor: "#221100",
						Intensity:   sceneformat.Float32(0.7),
					},
				},
				{
					ID: "panel",
					Light: &sceneformat.LightDoc{
						Kind:     sceneformat.LightArea,
						Size:     [2]float32{2, 1},
						Shape:    sceneformat.AreaRect,
						TwoSided: false,
					},
				},
			},
		}},
	}
	ours := cloneDoc(t, base)
	theirs := cloneDoc(t, base)
	ours.Environment.Hemisphere.SkyColor = "#99ccff"
	theirs.Environment.Hemisphere.GroundColor = "#443322"
	theirs.Environment.Hemisphere.Up = [3]float32{0, 1, 0.2}
	ours.Layers[0].Objects[0].Light.GroundColor = "#332211"
	theirs.Layers[0].Objects[0].Light.Intensity = sceneformat.Float32(1.1)
	ours.Layers[0].Objects[1].Light.TwoSided = true
	theirs.Layers[0].Objects[1].Light.Projector = "tex/gobo.png"

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	h := res.Doc.Environment.Hemisphere
	if h == nil || h.SkyColor != "#99ccff" || h.GroundColor != "#443322" || h.Up != ([3]float32{0, 1, 0.2}) {
		t.Fatalf("merged environment.hemisphere = %+v", h)
	}
	if got := res.Doc.Layers[0].Objects[0].Light; got.GroundColor != "#332211" || got.EffectiveIntensity() != 1.1 {
		t.Fatalf("merged hemi light = %+v", got)
	}
	if got := res.Doc.Layers[0].Objects[1].Light; !got.TwoSided || got.Projector != "tex/gobo.png" {
		t.Fatalf("merged area light = %+v", got)
	}
}

func TestMergeParticlesAutostartAndOnFinished(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Particles Merge",
		Layers: []sceneformat.LayerDoc{
			{
				Name: "fx",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "boom",
						Particles: &sceneformat.ParticlesRef{
							Effect: "fx/boom.effect.yaml",
						},
					},
				},
			},
		},
	}
	ours := base.Clone()
	theirs := base.Clone()
	ours.Layers[0].Objects[0].Particles.Autostart = sceneformat.Bool(false)
	theirs.Layers[0].Objects[0].Particles.OnFinished = "destroy"

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	got := res.Doc.Layers[0].Objects[0].Particles
	if got == nil || got.Autostart == nil || *got.Autostart || got.OnFinished != "destroy" {
		t.Fatalf("merged particles = %+v, want autostart=false onFinished=destroy", got)
	}

	// Cross-representation: one side switches CSS -> linear cleanly.
	cssBase := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{
			Hemisphere: &sceneformat.HemisphereDoc{
				SkyColor:    "#ffffff",
				GroundColor: "#222222",
			},
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID: "hemi",
				Light: &sceneformat.LightDoc{
					Kind:        sceneformat.LightHemisphere,
					Color:       "#ffffff",
					GroundColor: "#222222",
				},
			}},
		}},
	}
	oursSky := [3]float32{0.2, 0.4, 0.6}
	swOurs := cloneDoc(t, cssBase)
	swTheirs := cloneDoc(t, cssBase)
	swTheirs.Environment.Hemisphere.SkyColor = ""
	swTheirs.Environment.Hemisphere.SkyColorLinear = &oursSky
	swTheirs.Layers[0].Objects[0].Light.Color = ""
	swTheirs.Layers[0].Objects[0].Light.ColorLinear = &oursSky
	res, err = sceneformat.Merge(cssBase, swOurs, swTheirs)
	if err != nil {
		t.Fatalf("cross-rep one-sided Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("cross-rep one-sided unexpected conflicts: %+v", res.Conflicts)
	}
	if err := sceneformat.Validate(res.Doc); err != nil {
		t.Fatalf("cross-rep one-sided merged doc invalid: %v", err)
	}
	if res.Doc.Layers[0].Objects[0].Light.Color != "" || *res.Doc.Layers[0].Objects[0].Light.ColorLinear != oursSky {
		t.Fatalf("cross-rep one-sided light = %+v", res.Doc.Layers[0].Objects[0].Light)
	}

	// Cross-representation conflict: ours edits CSS, theirs switches to linear.
	// Must produce one conflict per color pair and keep a valid SceneDoc.
	cfOurs := cloneDoc(t, cssBase)
	cfTheirs := cloneDoc(t, cssBase)
	cfOurs.Environment.Hemisphere.SkyColor = "#ff0000"
	cfTheirs.Environment.Hemisphere.SkyColor = ""
	cfTheirs.Environment.Hemisphere.SkyColorLinear = &oursSky
	cfOurs.Layers[0].Objects[0].Light.Color = "#00ff00"
	cfTheirs.Layers[0].Objects[0].Light.Color = ""
	cfTheirs.Layers[0].Objects[0].Light.ColorLinear = &oursSky
	res, err = sceneformat.Merge(cssBase, cfOurs, cfTheirs)
	if err != nil {
		t.Fatalf("cross-rep conflict Merge: %v", err)
	}
	if len(res.Conflicts) != 2 {
		t.Fatalf("cross-rep conflicts = %d (%+v), want 2", len(res.Conflicts), res.Conflicts)
	}
	if err := sceneformat.Validate(res.Doc); err != nil {
		t.Fatalf("cross-rep conflict merged doc must stay valid, got: %v", err)
	}
	if res.Doc.Layers[0].Objects[0].Light.Color != "#00ff00" || res.Doc.Layers[0].Objects[0].Light.ColorLinear != nil {
		t.Fatalf("cross-rep conflict light = %+v, want ours CSS only", res.Doc.Layers[0].Objects[0].Light)
	}
}
