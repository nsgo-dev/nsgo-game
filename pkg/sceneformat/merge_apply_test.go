package sceneformat_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func applyBaseScene() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "Level",
		VirtualWidth:  640,
		VirtualHeight: 360,
		Camera: &sceneformat.CameraDoc{
			X:      320,
			Y:      180,
			Zoom:   sceneformat.Float32(1),
			Bounds: &sceneformat.BoundsDoc{Width: 100, Height: 100},
			Follow: &sceneformat.CameraFollowDoc{
				OffsetX:  1,
				DeadZone: &sceneformat.CameraDeadZoneDoc{Left: 0.1, Right: 0.1, Top: 0.1, Bottom: 0.1},
			},
			Shake: &sceneformat.CameraShakeDoc{MaxOffset: 4, Decay: 1},
		},
		Environment: &sceneformat.EnvironmentDoc{
			Sky:          &sceneformat.SkyDoc{Kind: sceneformat.SkyGradient, Zenith: "#203050", Horizon: "#708090", Ground: "#181818"},
			AmbientColor: "#ffffff",
			Fog:          &sceneformat.FogDoc{Mode: sceneformat.FogLinear, Color: "#8090a8", Start: 10, End: 80},
			Glow:         &sceneformat.GlowDoc{Intensity: sceneformat.Float32(0.6), Radius: 2},
		},
		Lighting2D: &sceneformat.Lighting2DDoc{
			Mode:           sceneformat.Lighting2DOverlay,
			BufferScale:    sceneformat.Float32(1),
			LightComposite: sceneformat.Lighting2DCompositeLighter,
		},
		Parameters: []sceneformat.SceneParameter{{
			Name:    "pos",
			Type:    sceneformat.ParameterVec2,
			Default: []float64{1, 2},
			Bind:    []sceneformat.ParameterBinding{{Object: "hero", Field: "position"}},
		}},
		Partition: &sceneformat.Partition{CellSize: 64, LoadRadius: 1, UnloadRadius: 2},
		DataLayers: []sceneformat.DataLayerDoc{
			{Name: "day"},
			{Name: "night", State: sceneformat.DataLayerLoaded},
			{Name: "quest", State: sceneformat.DataLayerUnloaded},
		},
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "hero"}},
		}},
	}
}

func dataLayerNamed(doc *sceneformat.SceneDoc, name string) any {
	for _, dl := range doc.DataLayers {
		if dl.Name == name {
			return dl
		}
	}
	return nil
}

// TestApplyConflictFieldTakesTheirs builds a conflict on every scene-scope field path Merge reports, resolves it with Theirs and checks the merged scene holds Theirs.
func TestApplyConflictFieldTakesTheirs(t *testing.T) {
	inherit := func(d *sceneformat.SceneDoc) {
		d.Inherits = "scenes/base.scene.yaml"
		d.ParameterValues = map[string]any{"speed": 1, "tint": map[string]any{"r": 1, "g": 2}, "gone": "x"}
		d.Parameters = nil
	}
	tests := []struct {
		field  string
		setup  func(*sceneformat.SceneDoc)
		ours   func(*sceneformat.SceneDoc)
		theirs func(*sceneformat.SceneDoc)
		get    func(*sceneformat.SceneDoc) any
	}{
		{field: "name",
			ours:   func(d *sceneformat.SceneDoc) { d.Name = "Mine" },
			theirs: func(d *sceneformat.SceneDoc) { d.Name = "Theirs" },
			get:    func(d *sceneformat.SceneDoc) any { return d.Name }},
		{field: "lightmaps",
			ours:   func(d *sceneformat.SceneDoc) { d.Lightmaps = "scenes/mine.lightmaps.yaml" },
			theirs: func(d *sceneformat.SceneDoc) { d.Lightmaps = "scenes/theirs.lightmaps.yaml" },
			get:    func(d *sceneformat.SceneDoc) any { return d.Lightmaps }},
		{field: "virtualWidth",
			ours:   func(d *sceneformat.SceneDoc) { d.VirtualWidth = 800 },
			theirs: func(d *sceneformat.SceneDoc) { d.VirtualWidth = 1024 },
			get:    func(d *sceneformat.SceneDoc) any { return d.VirtualWidth }},
		{field: "backgroundColor",
			ours:   func(d *sceneformat.SceneDoc) { d.BackgroundColor = "#111111" },
			theirs: func(d *sceneformat.SceneDoc) { d.BackgroundColor = "#222222" },
			get:    func(d *sceneformat.SceneDoc) any { return d.BackgroundColor }},
		{field: "camera.x",
			ours:   func(d *sceneformat.SceneDoc) { d.Camera.X = 1 },
			theirs: func(d *sceneformat.SceneDoc) { d.Camera.X = 2 },
			get:    func(d *sceneformat.SceneDoc) any { return d.Camera.X }},
		{field: "camera.zoom",
			ours:   func(d *sceneformat.SceneDoc) { d.Camera.Zoom = sceneformat.Float32(2) },
			theirs: func(d *sceneformat.SceneDoc) { d.Camera.Zoom = sceneformat.Float32(3) },
			get:    func(d *sceneformat.SceneDoc) any { return *d.Camera.Zoom }},
		{field: "camera.bounds.width",
			ours:   func(d *sceneformat.SceneDoc) { d.Camera.Bounds.Width = 200 },
			theirs: func(d *sceneformat.SceneDoc) { d.Camera.Bounds.Width = 300 },
			get:    func(d *sceneformat.SceneDoc) any { return d.Camera.Bounds.Width }},
		{field: "camera.follow.offsetX",
			ours:   func(d *sceneformat.SceneDoc) { d.Camera.Follow.OffsetX = 5 },
			theirs: func(d *sceneformat.SceneDoc) { d.Camera.Follow.OffsetX = 6 },
			get:    func(d *sceneformat.SceneDoc) any { return d.Camera.Follow.OffsetX }},
		{field: "camera.follow.deadZone.left",
			ours:   func(d *sceneformat.SceneDoc) { d.Camera.Follow.DeadZone.Left = 0.2 },
			theirs: func(d *sceneformat.SceneDoc) { d.Camera.Follow.DeadZone.Left = 0.3 },
			get:    func(d *sceneformat.SceneDoc) any { return d.Camera.Follow.DeadZone.Left }},
		{field: "camera.shake.decay",
			ours:   func(d *sceneformat.SceneDoc) { d.Camera.Shake.Decay = 2 },
			theirs: func(d *sceneformat.SceneDoc) { d.Camera.Shake.Decay = 3 },
			get:    func(d *sceneformat.SceneDoc) any { return d.Camera.Shake.Decay }},
		{field: "camera",
			ours:   func(d *sceneformat.SceneDoc) { d.Camera = nil },
			theirs: func(d *sceneformat.SceneDoc) { d.Camera.X = 7 },
			get:    func(d *sceneformat.SceneDoc) any { return d.Camera }},
		{field: "environment.sky.zenith",
			ours:   func(d *sceneformat.SceneDoc) { d.Environment.Sky.Zenith = "#000001" },
			theirs: func(d *sceneformat.SceneDoc) { d.Environment.Sky.Zenith = "#000002" },
			get:    func(d *sceneformat.SceneDoc) any { return d.Environment.Sky.Zenith }},
		{field: "environment.fog.end",
			ours:   func(d *sceneformat.SceneDoc) { d.Environment.Fog.End = 90 },
			theirs: func(d *sceneformat.SceneDoc) { d.Environment.Fog.End = 100 },
			get:    func(d *sceneformat.SceneDoc) any { return d.Environment.Fog.End }},
		{field: "environment.glow.radius",
			ours:   func(d *sceneformat.SceneDoc) { d.Environment.Glow.Radius = 3 },
			theirs: func(d *sceneformat.SceneDoc) { d.Environment.Glow.Radius = 4 },
			get:    func(d *sceneformat.SceneDoc) any { return d.Environment.Glow.Radius }},
		{field: "environment",
			ours:   func(d *sceneformat.SceneDoc) { d.Environment.AmbientColor = "#eeeeee" },
			theirs: func(d *sceneformat.SceneDoc) { d.Environment = nil },
			get:    func(d *sceneformat.SceneDoc) any { return d.Environment }},
		{field: "lighting2d.mode",
			ours:   func(d *sceneformat.SceneDoc) { d.Lighting2D.Mode = sceneformat.Lighting2DMultiply },
			theirs: func(d *sceneformat.SceneDoc) { d.Lighting2D.Mode = "" },
			get:    func(d *sceneformat.SceneDoc) any { return d.Lighting2D.Mode }},
		{field: "lighting2d.bufferScale",
			ours:   func(d *sceneformat.SceneDoc) { d.Lighting2D.BufferScale = sceneformat.Float32(0.5) },
			theirs: func(d *sceneformat.SceneDoc) { d.Lighting2D.BufferScale = sceneformat.Float32(0.25) },
			get:    func(d *sceneformat.SceneDoc) any { return *d.Lighting2D.BufferScale }},
		{field: "lighting2d.lightComposite",
			ours:   func(d *sceneformat.SceneDoc) { d.Lighting2D.LightComposite = sceneformat.Lighting2DCompositeSourceOver },
			theirs: func(d *sceneformat.SceneDoc) { d.Lighting2D.LightComposite = "" },
			get:    func(d *sceneformat.SceneDoc) any { return d.Lighting2D.LightComposite }},
		{field: "lighting2d",
			ours:   func(d *sceneformat.SceneDoc) { d.Lighting2D.Mode = sceneformat.Lighting2DMultiply },
			theirs: func(d *sceneformat.SceneDoc) { d.Lighting2D = nil },
			get:    func(d *sceneformat.SceneDoc) any { return d.Lighting2D }},
		{field: "parameterValues.speed", setup: inherit,
			ours:   func(d *sceneformat.SceneDoc) { d.ParameterValues["speed"] = 2 },
			theirs: func(d *sceneformat.SceneDoc) { d.ParameterValues["speed"] = 3 },
			get:    func(d *sceneformat.SceneDoc) any { return d.ParameterValues["speed"] }},
		{field: "parameterValues.tint.r", setup: inherit,
			ours:   func(d *sceneformat.SceneDoc) { d.ParameterValues["tint"].(map[string]any)["r"] = 5 },
			theirs: func(d *sceneformat.SceneDoc) { d.ParameterValues["tint"].(map[string]any)["r"] = 6 },
			get:    func(d *sceneformat.SceneDoc) any { return d.ParameterValues["tint"] }},
		{field: "parameterValues.gone", setup: inherit,
			ours:   func(d *sceneformat.SceneDoc) { d.ParameterValues["gone"] = "y" },
			theirs: func(d *sceneformat.SceneDoc) { delete(d.ParameterValues, "gone") },
			get: func(d *sceneformat.SceneDoc) any {
				v, ok := d.ParameterValues["gone"]
				return [2]any{v, ok}
			}},
		{field: "parameters",
			ours:   func(d *sceneformat.SceneDoc) { d.Parameters[0].Default = []float64{3, 4} },
			theirs: func(d *sceneformat.SceneDoc) { d.Parameters[0].Default = []float64{5, 6} },
			get:    func(d *sceneformat.SceneDoc) any { return d.Parameters }},
		{field: "partition",
			ours:   func(d *sceneformat.SceneDoc) { d.Partition.CellSize = 128 },
			theirs: func(d *sceneformat.SceneDoc) { d.Partition.CellSize = 256 },
			get:    func(d *sceneformat.SceneDoc) any { return d.Partition }},
		{field: "dataLayers.night",
			ours:   func(d *sceneformat.SceneDoc) { d.DataLayers[1].State = sceneformat.DataLayerActive },
			theirs: func(d *sceneformat.SceneDoc) { d.DataLayers[1].State = sceneformat.DataLayerUnloaded },
			get:    func(d *sceneformat.SceneDoc) any { return d.DataLayers }},
		{field: "dataLayers.quest",
			ours:   func(d *sceneformat.SceneDoc) { d.DataLayers = d.DataLayers[:2] },
			theirs: func(d *sceneformat.SceneDoc) { d.DataLayers[2].Parent = "night" },
			get:    func(d *sceneformat.SceneDoc) any { return d.DataLayers }},
		{field: "dataLayers.day",
			ours:   func(d *sceneformat.SceneDoc) { d.DataLayers[0].EditorOnly = true },
			theirs: func(d *sceneformat.SceneDoc) { d.DataLayers = d.DataLayers[1:] },
			get:    func(d *sceneformat.SceneDoc) any { return dataLayerNamed(d, "day") }},
	}
	for _, tc := range tests {
		t.Run(tc.field, func(t *testing.T) {
			base := applyBaseScene()
			if tc.setup != nil {
				tc.setup(base)
			}
			ours := cloneDoc(t, base)
			theirs := cloneDoc(t, base)
			tc.ours(ours)
			tc.theirs(theirs)
			res, err := sceneformat.Merge(base, ours, theirs)
			if err != nil {
				t.Fatalf("Merge: %v", err)
			}
			var found bool
			for _, c := range res.Conflicts {
				if c.Scope != "scene" {
					t.Fatalf("unexpected %s conflict on %q", c.Scope, c.Field)
				}
				if c.Field == tc.field {
					found = true
				}
				if err := sceneformat.ApplyConflictField(res.Doc, theirs, c); err != nil {
					t.Fatalf("ApplyConflictField(%q): %v", c.Field, err)
				}
			}
			if !found {
				t.Fatalf("Merge reported %+v, want a conflict on %q", res.Conflicts, tc.field)
			}
			if got, want := tc.get(res.Doc), tc.get(theirs); !reflect.DeepEqual(got, want) {
				t.Fatalf("after taking theirs, %s = %#v, want %#v", tc.field, got, want)
			}
			if err := sceneformat.Validate(res.Doc); err != nil {
				t.Fatalf("resolved scene does not validate: %v", err)
			}
		})
	}
}

func TestApplyConflictFieldDoesNotAliasSource(t *testing.T) {
	dst := applyBaseScene()
	src := applyBaseScene()
	src.Partition.Grids = []sceneformat.PartitionGrid{{Name: "far", CellSize: 512, LoadRadius: 1, UnloadRadius: 1}}
	if err := sceneformat.ApplyConflictField(dst, src, sceneformat.MergeConflict{Kind: sceneformat.ConflictField, Scope: "scene", Field: "partition"}); err != nil {
		t.Fatalf("ApplyConflictField: %v", err)
	}
	src.Partition.Grids[0].Name = "changed"
	src.Partition.CellSize = 1
	if dst.Partition.Grids[0].Name != "far" || dst.Partition.CellSize != 64 {
		t.Fatalf("dst partition follows later edits to src: %+v", dst.Partition)
	}
}

func TestApplyConflictFieldRejectsUnknownPaths(t *testing.T) {
	dst, src := applyBaseScene(), applyBaseScene()
	for _, c := range []sceneformat.MergeConflict{
		{Kind: sceneformat.ConflictField, Scope: "scene", Field: "layers"},
		{Kind: sceneformat.ConflictField, Scope: "scene", Field: "bogus"},
		{Kind: sceneformat.ConflictField, Scope: "scene", Field: "camera.bogus"},
		{Kind: sceneformat.ConflictField, Scope: "scene", Field: "environment.fog.bogus"},
		{Kind: sceneformat.ConflictField, Scope: "scene", Field: "parameters.0"},
		{Kind: sceneformat.ConflictField, Scope: "scene", Field: ""},
		{Kind: sceneformat.ConflictField, Scope: "object", Field: "x"},
		{Kind: sceneformat.ConflictValidation, Scope: "scene", Field: "name"},
	} {
		if err := sceneformat.ApplyConflictField(dst, src, c); err == nil {
			t.Errorf("ApplyConflictField(%s %q) = nil, want an error", c.Scope, c.Field)
		}
	}
}

func TestApplyObjectConflictField(t *testing.T) {
	newObj := func() *sceneformat.ObjectDoc {
		return &sceneformat.ObjectDoc{
			ID:         "door",
			X:          1,
			Groups:     []string{"doors"},
			Sprite:     &sceneformat.SpriteRef{Atlas: "props", Frame: "door"},
			Components: map[string]any{"patrol": map[string]any{"from": 1, "to": 2}},
			Limits:     map[string]sceneformat.TransformLimit{"hinge": {Min: sceneformat.Float32(0)}},
		}
	}
	dst, src := newObj(), newObj()
	src.X = 9
	src.Groups = []string{"doors", "locked"}
	src.Sprite.Frame = "door_open"
	src.Components["patrol"].(map[string]any)["to"] = 5
	src.Limits["hinge"] = sceneformat.TransformLimit{Min: sceneformat.Float32(-1)}
	for _, field := range []string{"x", "groups", "sprite.frame", "components.patrol.to", "limits.hinge.min"} {
		if err := sceneformat.ApplyObjectConflictField(dst, src, field); err != nil {
			t.Fatalf("ApplyObjectConflictField(%q): %v", field, err)
		}
	}
	if !reflect.DeepEqual(dst, src) {
		t.Fatalf("after taking every field, dst = %+v, want %+v", dst, src)
	}
	src.Groups[1] = "changed"
	if dst.Groups[1] != "locked" {
		t.Fatalf("dst groups follow later edits to src: %v", dst.Groups)
	}

	for _, field := range []string{"id", "children", "bogus", "sprite.bogus", ""} {
		if err := sceneformat.ApplyObjectConflictField(dst, src, field); err == nil {
			t.Errorf("ApplyObjectConflictField(%q) = nil, want an error", field)
		}
	}
}

// TestApplyObjectConflictFieldKnowsEveryField keeps ApplyObjectConflictField in step with ObjectDoc: every field Merge can report by its YAML name resolves.
func TestApplyObjectConflictFieldKnowsEveryField(t *testing.T) {
	typ := reflect.TypeFor[sceneformat.ObjectDoc]()
	for i := range typ.NumField() {
		name, _, _ := strings.Cut(typ.Field(i).Tag.Get("yaml"), ",")
		if name == "" || name == "-" || name == "id" || name == "children" {
			continue
		}
		dst, src := &sceneformat.ObjectDoc{ID: "a"}, &sceneformat.ObjectDoc{ID: "a"}
		if err := sceneformat.ApplyObjectConflictField(dst, src, name); err != nil {
			t.Errorf("ApplyObjectConflictField(%q): %v", name, err)
		}
	}
}
