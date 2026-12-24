package sceneformat_test

import (
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestRenderSettingsRoundTripAndHelpers(t *testing.T) {
	raw := `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v4.json
version: 4
name: Anamorphic Shot
render:
  resolution: [1920, 1080]
  pixelAspect: 2
  fps: 24
  frameRange: [1, 250]
layers:
  - name: world
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if doc.Render == nil {
		t.Fatal("doc.Render is nil")
	}
	if doc.Render.Resolution == nil || *doc.Render.Resolution != [2]int{1920, 1080} {
		t.Fatalf("Resolution = %v, want [1920 1080]", doc.Render.Resolution)
	}
	if doc.Render.PixelAspect == nil || *doc.Render.PixelAspect != 2 {
		t.Fatalf("PixelAspect = %v, want 2", doc.Render.PixelAspect)
	}
	if doc.Render.FPS == nil || *doc.Render.FPS != 24 {
		t.Fatalf("FPS = %v, want 24", doc.Render.FPS)
	}
	if doc.Render.FrameRange == nil || *doc.Render.FrameRange != [2]int{1, 250} {
		t.Fatalf("FrameRange = %v, want [1 250]", doc.Render.FrameRange)
	}

	enc, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(enc) != raw {
		t.Fatalf("Encode mismatch:\ngot:\n%s\nwant:\n%s", enc, raw)
	}

	// Helpers with explicit render settings.
	w, h := doc.Render.EffectiveResolution(1280, 720)
	if w != 1920 || h != 1080 {
		t.Errorf("EffectiveResolution = (%d, %d), want (1920, 1080)", w, h)
	}
	if got := doc.Render.EffectivePixelAspect(); got != 2 {
		t.Errorf("EffectivePixelAspect = %v, want 2", got)
	}
	wantAspect := float32(1920) * 2 / float32(1080)
	if got := doc.Render.EffectiveAspect(1920, 1080); !(math.Abs(float64(got-wantAspect)) <= 1e-5) {
		t.Errorf("EffectiveAspect(1920, 1080) = %v, want %v", got, wantAspect)
	}
	if got := doc.Render.EffectiveAspect(0, 0); !(math.Abs(float64(got-wantAspect)) <= 1e-5) {
		t.Errorf("EffectiveAspect(0, 0) = %v, want %v (from Resolution)", got, wantAspect)
	}

	// Helpers on nil RenderDoc.
	var nilRender *sceneformat.RenderDoc
	w, h = nilRender.EffectiveResolution(1280, 720)
	if w != 1280 || h != 720 {
		t.Errorf("nil.EffectiveResolution = (%d, %d), want (1280, 720)", w, h)
	}
	if got := nilRender.EffectivePixelAspect(); got != 1 {
		t.Errorf("nil.EffectivePixelAspect = %v, want 1", got)
	}
	if got := nilRender.EffectiveAspect(640, 480); !(math.Abs(float64(got-640.0/480.0)) <= 1e-5) {
		t.Errorf("nil.EffectiveAspect(640, 480) = %v, want %v", got, 640.0/480.0)
	}
	if got := nilRender.EffectiveAspect(0, 0); got != 1 {
		t.Errorf("nil.EffectiveAspect(0, 0) = %v, want 1", got)
	}
}

func TestRenderSettingsValidation(t *testing.T) {
	base := func(r *sceneformat.RenderDoc) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Render:  r,
			Layers:  []sceneformat.LayerDoc{{Name: "world"}},
		}
	}
	cases := []struct {
		name string
		doc  *sceneformat.SceneDoc
		want string
	}{
		{"zero width", base(&sceneformat.RenderDoc{Resolution: &[2]int{0, 720}}), "render.resolution"},
		{"zero height", base(&sceneformat.RenderDoc{Resolution: &[2]int{1280, 0}}), "render.resolution"},
		{"negative width", base(&sceneformat.RenderDoc{Resolution: &[2]int{-640, 480}}), "render.resolution"},
		{"zero pixelAspect", base(&sceneformat.RenderDoc{PixelAspect: sceneformat.Float32(0)}), "render.pixelAspect"},
		{"negative pixelAspect", base(&sceneformat.RenderDoc{PixelAspect: sceneformat.Float32(-1.5)}), "render.pixelAspect"},
		{"nan pixelAspect", base(&sceneformat.RenderDoc{PixelAspect: sceneformat.Float32(float32(math.NaN()))}), "render.pixelAspect"},
		{"inf pixelAspect", base(&sceneformat.RenderDoc{PixelAspect: sceneformat.Float32(float32(math.Inf(1)))}), "render.pixelAspect"},
		{"zero fps", base(&sceneformat.RenderDoc{FPS: sceneformat.Float32(0)}), "render.fps"},
		{"negative fps", base(&sceneformat.RenderDoc{FPS: sceneformat.Float32(-24)}), "render.fps"},
		{"nan fps", base(&sceneformat.RenderDoc{FPS: sceneformat.Float32(float32(math.NaN()))}), "render.fps"},
		{"inverted frameRange", base(&sceneformat.RenderDoc{FrameRange: &[2]int{250, 1}}), "render.frameRange"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := sceneformat.Validate(tc.doc)
			if err == nil {
				t.Fatalf("Validate succeeded, want error at %s", tc.want)
			}
			fe, ok := err.(*sceneformat.FieldError)
			if !ok {
				t.Fatalf("err = %T (%v), want *FieldError", err, err)
			}
			if got := strings.Join(fe.Path, "."); got != tc.want {
				t.Fatalf("FieldError.Path = %q, want %q (%v)", got, tc.want, err)
			}
		})
	}

	// Single-frame range [10, 10] is valid.
	if err := sceneformat.Validate(base(&sceneformat.RenderDoc{FrameRange: &[2]int{10, 10}})); err != nil {
		t.Fatalf("single-frame range rejected: %v", err)
	}

	// Unknown field and non-2-element resolution/frameRange arrays are refused by Parse.
	for _, tc := range []struct {
		name string
		yaml string
	}{
		{"unknown field", "version: 4\nrender:\n  resolution: [640, 480]\n  codec: h264\nlayers:\n  - name: world\n"},
		{"empty resolution", "version: 4\nrender:\n  resolution: []\nlayers:\n  - name: world\n"},
		{"partial resolution", "version: 4\nrender:\n  resolution: [640]\nlayers:\n  - name: world\n"},
		{"oversized resolution", "version: 4\nrender:\n  resolution: [640, 480, 2]\nlayers:\n  - name: world\n"},
		{"empty frameRange", "version: 4\nrender:\n  frameRange: []\nlayers:\n  - name: world\n"},
		{"zero single frameRange", "version: 4\nrender:\n  frameRange: [0]\nlayers:\n  - name: world\n"},
		{"negative single frameRange", "version: 4\nrender:\n  frameRange: [-5]\nlayers:\n  - name: world\n"},
		{"oversized frameRange", "version: 4\nrender:\n  frameRange: [1, 2, 3]\nlayers:\n  - name: world\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := sceneformat.Parse([]byte(tc.yaml)); err == nil {
				t.Fatalf("Parse accepted %s", tc.name)
			}
		})
	}
}

func TestRenderSettingsCloneResolveAndMerge(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Render: &sceneformat.RenderDoc{
			Resolution:  &[2]int{1920, 1080},
			PixelAspect: sceneformat.Float32(1.0),
			FPS:         sceneformat.Float32(24),
			FrameRange:  &[2]int{1, 100},
		},
		Layers: []sceneformat.LayerDoc{{Name: "world"}},
	}

	// Clone deep-copies every pointer field.
	cloned := base.Clone()
	cloned.Render.Resolution[0] = 640
	*cloned.Render.PixelAspect = 2.0
	*cloned.Render.FPS = 60
	cloned.Render.FrameRange[1] = 200
	if *base.Render.Resolution != [2]int{1920, 1080} || *base.Render.PixelAspect != 1.0 || *base.Render.FPS != 24 || *base.Render.FrameRange != [2]int{1, 100} {
		t.Fatalf("Clone mutated base.Render: %+v", base.Render)
	}

	// Inheritance: child without render keeps base's render; child with render replaces it.
	baseYAML, err := sceneformat.Encode(base)
	if err != nil {
		t.Fatalf("Encode(base): %v", err)
	}
	scenes := mapScenes{"base.scene.yaml": string(baseYAML)}
	childKeep := &sceneformat.SceneDoc{
		Version:  sceneformat.CurrentVersion,
		Inherits: "base.scene.yaml",
	}
	resKeep, err := sceneformat.Resolve(childKeep, scenes)
	if err != nil {
		t.Fatalf("Resolve(childKeep): %v", err)
	}
	if resKeep.Render == nil || *resKeep.Render.Resolution != [2]int{1920, 1080} || *resKeep.Render.FPS != 24 {
		t.Fatalf("inherited Render = %+v, want base render", resKeep.Render)
	}

	childOverride := &sceneformat.SceneDoc{
		Version:  sceneformat.CurrentVersion,
		Inherits: "base.scene.yaml",
		Render:   &sceneformat.RenderDoc{Resolution: &[2]int{1280, 720}, FPS: sceneformat.Float32(30)},
	}
	resOverride, err := sceneformat.Resolve(childOverride, scenes)
	if err != nil {
		t.Fatalf("Resolve(childOverride): %v", err)
	}
	if resOverride.Render == nil || *resOverride.Render.Resolution != [2]int{1280, 720} || *resOverride.Render.FPS != 30 || resOverride.Render.PixelAspect != nil {
		t.Fatalf("overridden Render = %+v, want 1280x720 @ 30fps", resOverride.Render)
	}

	// 3-way Merge: non-overlapping edits combine cleanly.
	ours := base.Clone()
	ours.Render.Resolution = &[2]int{3840, 2160}
	ours.Render.PixelAspect = sceneformat.Float32(2.0)
	theirs := base.Clone()
	theirs.Render.FPS = sceneformat.Float32(60)
	theirs.Render.FrameRange = &[2]int{1, 240}
	merged, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if merged.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", merged.Conflicts)
	}
	if *merged.Doc.Render.Resolution != [2]int{3840, 2160} || *merged.Doc.Render.PixelAspect != 2.0 || *merged.Doc.Render.FPS != 60 || *merged.Doc.Render.FrameRange != [2]int{1, 240} {
		t.Fatalf("merged Render = %+v", merged.Doc.Render)
	}

	// 3-way Merge: conflicting edit on fps + ApplyConflictField resolves it.
	oursConflict := base.Clone()
	oursConflict.Render.FPS = sceneformat.Float32(30)
	theirsConflict := base.Clone()
	theirsConflict.Render.FPS = sceneformat.Float32(60)
	resConflict, err := sceneformat.Merge(base, oursConflict, theirsConflict)
	if err != nil {
		t.Fatalf("Merge conflict: %v", err)
	}
	if len(resConflict.Conflicts) != 1 || resConflict.Conflicts[0].Field != "render.fps" {
		t.Fatalf("conflicts = %+v, want one on render.fps", resConflict.Conflicts)
	}
	resolved := resConflict.Doc.Clone()
	if err := sceneformat.ApplyConflictField(resolved, theirsConflict, resConflict.Conflicts[0]); err != nil {
		t.Fatalf("ApplyConflictField: %v", err)
	}
	if resolved.Render == nil || resolved.Render.FPS == nil || *resolved.Render.FPS != 60 {
		t.Fatalf("after ApplyConflictField FPS = %v, want 60", resolved.Render)
	}

	// 3-way Merge: delete/modify conflict when one side removes render and the other edits it.
	oursDel := base.Clone()
	oursDel.Render = nil
	theirsMod := base.Clone()
	theirsMod.Render.FPS = sceneformat.Float32(48)
	resDelMod, err := sceneformat.Merge(base, oursDel, theirsMod)
	if err != nil {
		t.Fatalf("Merge delete/modify: %v", err)
	}
	if len(resDelMod.Conflicts) != 1 || resDelMod.Conflicts[0].Kind != sceneformat.ConflictDeleteModify || resDelMod.Conflicts[0].Field != "render" {
		t.Fatalf("conflicts = %+v, want delete/modify on render", resDelMod.Conflicts)
	}
}

func TestRenderSettingsSchemaValidation(t *testing.T) {
	schema, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema: %v", err)
	}
	valid := map[string]any{
		"version": 4,
		"render": map[string]any{
			"resolution":  []any{1920, 1080},
			"pixelAspect": 2.0,
			"fps":         24,
			"frameRange":  []any{1, 250},
		},
	}
	if err := schema.Validate(valid); err != nil {
		t.Fatalf("valid scene with render failed schema validation: %v", err)
	}
	invalid := map[string]any{
		"version": 4,
		"render": map[string]any{
			"pixelAspect": 0,
		},
	}
	if err := schema.Validate(invalid); err == nil {
		t.Fatal("schema accepted pixelAspect: 0")
	}
}

func TestRenderSettingsPartitionScenePreservesAndClones(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Partitioned",
		Render: &sceneformat.RenderDoc{
			Resolution:  &[2]int{1920, 1080},
			PixelAspect: sceneformat.Float32(2.0),
			FPS:         sceneformat.Float32(24),
			FrameRange:  &[2]int{1, 120},
		},
		Partition: &sceneformat.Partition{
			CellSize:     64,
			LoadRadius:   1,
			UnloadRadius: 2,
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "a", X: 10, Y: 10, AlwaysLoaded: true},
				{ID: "b", X: 100, Y: 10},
			},
		}},
	}
	res, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{})
	if err != nil {
		t.Fatalf("PartitionScene: %v", err)
	}
	if res.AlwaysLoaded == nil || res.AlwaysLoaded.Render == nil {
		t.Fatal("AlwaysLoaded.Render is nil")
	}
	got := res.AlwaysLoaded.Render
	if got.Resolution == nil || *got.Resolution != [2]int{1920, 1080} ||
		got.PixelAspect == nil || *got.PixelAspect != 2.0 ||
		got.FPS == nil || *got.FPS != 24 ||
		got.FrameRange == nil || *got.FrameRange != [2]int{1, 120} {
		t.Fatalf("AlwaysLoaded.Render = %+v, want copy of doc.Render", got)
	}
	// Mutating doc.Render must not affect AlwaysLoaded.Render.
	doc.Render.Resolution[0] = 640
	*doc.Render.PixelAspect = 1.0
	*doc.Render.FPS = 60
	doc.Render.FrameRange[1] = 240
	if *got.Resolution != [2]int{1920, 1080} || *got.PixelAspect != 2.0 || *got.FPS != 24 || *got.FrameRange != [2]int{1, 120} {
		t.Fatalf("PartitionScene shared Render pointers with input doc: %+v", got)
	}
}
