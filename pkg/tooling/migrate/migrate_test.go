package migrate_test

import (
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/migrate"
	"go.yaml.in/yaml/v3"
)

// identity is a Canonical function that accepts any document.
func identity(data []byte) ([]byte, error) { return data, nil }

func matchSuffix(s string) func(string) bool {
	return func(name string) bool { return strings.HasSuffix(name, s) }
}

func TestRegisterRefusesInvalidFormats(t *testing.T) {
	valid := migrate.Format{Name: "thing", Match: matchSuffix(".thing.yaml"), Current: 3, Steps: []migrate.Step{{From: 2, To: 3}, {From: 1, To: 2}}, Canonical: identity}
	for _, tc := range []struct {
		name string
		edit func(*migrate.Format)
		want string
	}{
		{"no name", func(f *migrate.Format) { f.Name = "" }, "no name"},
		{"no match", func(f *migrate.Format) { f.Match = nil }, "needs Match"},
		{"no canonical", func(f *migrate.Format) { f.Canonical = nil }, "needs Match and Canonical"},
		{"current below 1", func(f *migrate.Format) { f.Current = 0; f.Steps = nil }, "current version 0"},
		{"backward step", func(f *migrate.Format) { f.Steps = []migrate.Step{{From: 3, To: 3}} }, "from version 3 to 3"},
		{"gap", func(f *migrate.Format) {
			f.Steps = []migrate.Step{{From: 1, To: 2}}
			f.Steps = append(f.Steps, migrate.Step{From: 4, To: 5})
			f.Current = 5
		}, "followed by one from version 4"},
		{"short of current", func(f *migrate.Format) { f.Current = 4 }, "not at its current version 4"},
		{"min readable above current", func(f *migrate.Format) { f.MinReadable = 4 }, "MinReadable 4 outside [1, 3]"},
		{"min readable below min version", func(f *migrate.Format) {
			f.Steps = []migrate.Step{{From: 2, To: 3}}
			f.MinReadable = 1
		}, "MinReadable 1 outside [2, 3]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := valid
			f.Steps = slices.Clone(valid.Steps)
			tc.edit(&f)
			_, err := migrate.NewRegistry(f)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("NewRegistry error = %v, want one containing %q", err, tc.want)
			}
		})
	}

	r, err := migrate.NewRegistry(valid)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Register(valid); err == nil || !strings.Contains(err.Error(), "registered twice") {
		t.Fatalf("second Register error = %v", err)
	}
	got, ok := r.Lookup("thing")
	if !ok || got.MinVersion() != 1 || got.Steps[0].From != 1 {
		t.Fatalf("Lookup = %+v, %v; want steps sorted from version 1", got, ok)
	}
}

func TestMigrateAppliesStepsInOrderAndStopsAtTarget(t *testing.T) {
	var applied []string
	step := func(label string) func(*migrate.File) error {
		return func(f *migrate.File) error {
			applied = append(applied, label)
			if v := f.Get("version"); v.Value != label[:1] {
				t.Errorf("step %s saw version %s", label, v.Value)
			}
			if label == "1-2" {
				f.Set("renamed", f.Get("old"))
				f.Delete("old")
			}
			return nil
		}
	}
	r, err := migrate.NewRegistry(migrate.Format{
		Name:      "thing",
		Match:     matchSuffix(".thing.yaml"),
		Current:   3,
		Steps:     []migrate.Step{{From: 1, To: 2, Apply: step("1-2")}, {From: 2, To: 3, Apply: step("2-3")}},
		Canonical: identity,
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err := r.Migrate("a.thing.yaml", []byte("version: 1\nold: x\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := "version: 3\nrenamed: x\n"; string(res.Data) != want || !res.Changed || res.From != 1 || res.To != 3 || res.Format != "thing" {
		t.Fatalf("Migrate = %+v (%q), want %q from 1 to 3", res, res.Data, want)
	}
	if !slices.Equal(applied, []string{"1-2", "2-3"}) {
		t.Fatalf("applied %v", applied)
	}

	applied = nil
	res, err = r.Migrate("a.thing.yaml", []byte("version: 1\nold: x\n"), map[string]int{"thing": 2})
	if err != nil {
		t.Fatal(err)
	}
	if string(res.Data) != "version: 2\nrenamed: x\n" || res.To != 2 || !slices.Equal(applied, []string{"1-2"}) {
		t.Fatalf("Migrate to 2 = %q to %d, applied %v", res.Data, res.To, applied)
	}

	// At or above the target, the file is returned as read, comments and all.
	const current = "# kept\nversion: 3\nrenamed: x\n"
	res, err = r.Migrate("a.thing.yaml", []byte(current), map[string]int{"thing": 2})
	if err != nil || res.Changed || string(res.Data) != current || res.From != 3 || res.To != 3 {
		t.Fatalf("Migrate current = %+v, %v", res, err)
	}

	for _, tc := range []struct{ data, want string }{
		{"version: 4\n", "newer than this engine's version 3"},
		{"version: 0\n", "can no longer be upgraded"},
		{"old: x\n", "no version field"},
		{"version: \"1\"\n", "not an integer"},
		{"version: 1\n---\nversion: 1\n", "more than one YAML document"},
		{"- version: 1\n", "not a YAML mapping"},
		{"", "empty file"},
	} {
		if _, err := r.Migrate("a.thing.yaml", []byte(tc.data), nil); err == nil || !strings.Contains(err.Error(), tc.want) || !strings.HasPrefix(err.Error(), "a.thing.yaml: ") {
			t.Errorf("Migrate(%q) error = %v, want one naming the file and containing %q", tc.data, err, tc.want)
		}
	}
	if _, err := r.Migrate("a.other.yaml", []byte("version: 1\n"), nil); err == nil || !strings.Contains(err.Error(), "no registered format") {
		t.Errorf("unmatched Migrate error = %v", err)
	}
}

func TestMigrateReportsStepAndCanonicalErrors(t *testing.T) {
	boom := errors.New("boom")
	r, err := migrate.NewRegistry(migrate.Format{
		Name: "thing", Match: matchSuffix(".thing.yaml"), Current: 2,
		Steps:     []migrate.Step{{From: 1, To: 2, Apply: func(*migrate.File) error { return boom }}},
		Canonical: identity,
	}, migrate.Format{
		Name: "strict", Match: matchSuffix(".strict.yaml"), Current: 2,
		Steps:     []migrate.Step{{From: 1, To: 2}},
		Canonical: func([]byte) ([]byte, error) { return nil, boom },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Migrate("a.thing.yaml", []byte("version: 1\n"), nil); !errors.Is(err, boom) || !strings.Contains(err.Error(), "thing version 1 to 2") {
		t.Errorf("step error = %v", err)
	}
	if _, err := r.Migrate("a.strict.yaml", []byte("version: 1\n"), nil); !errors.Is(err, boom) || !strings.Contains(err.Error(), "after upgrading from version 1") {
		t.Errorf("canonical error = %v", err)
	}
}

func TestCheckTargets(t *testing.T) {
	r, err := migrate.Builtin(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.CheckTargets(map[string]int{"scene": 3, "cutscene": 1, "replay": 1, "mod": 2}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		targets map[string]int
		want    string
	}{
		{map[string]int{"sceen": 3}, `unknown format "sceen" (known: project, scene, cutscene, replay, screen, tileset, import, source, mod)`},
		{map[string]int{"scene": 9}, `format "scene" cannot be upgraded to version 9 (versions 1 to 4)`},
	} {
		if err := r.CheckTargets(tc.targets); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("CheckTargets(%v) = %v, want %q", tc.targets, err, tc.want)
		}
	}
}

// TestBuiltinReachesCurrentVersions fails when a format package raises its current version without a step here to reach it.
func TestBuiltinReachesCurrentVersions(t *testing.T) {
	r, err := migrate.Builtin(nil)
	if err != nil {
		t.Fatal(err)
	}
	wantFormats := map[string]struct{ min, current int }{
		"project":  {1, project.CurrentVersion},
		"scene":    {sceneformat.MinVersion, sceneformat.CurrentVersion},
		"cutscene": {cutscene.MinVersion, cutscene.CurrentVersion},
		"replay":   {1, replay.FormatVersion},
		"screen":   {gameui.ScreenMinVersion, gameui.ScreenFormatVersion},
		"tileset":  {tilemap.TilesetFormatVersion, tilemap.TilesetCurrentVersion},
		"import":   {importsettings.MinVersion, importsettings.CurrentVersion},
		"source":   {importsettings.AssetSourceVersion, importsettings.AssetSourceCurrentVersion},
		"mod":      {modding.MinManifestVersion, modding.ManifestVersion},
	}
	for name, want := range wantFormats {
		f, ok := r.Lookup(name)
		if !ok || f.Current != want.current || f.MinVersion() != want.min {
			t.Errorf("format %q = current %d from %d, want current %d from %d", name, f.Current, f.MinVersion(), want.current, want.min)
		}
	}
}

const (
	sceneV1 = `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v1.json
version: 1
name: Hall
layers:
  - name: props
    objects:
      - id: button
        x: 40
        components:
          button: {}
`
	sceneV2 = `version: 2
name: Room
layers:
  - name: props
    objects:
      - id: door
        scene: scenes/hall.scene.yaml
`
	sceneV3 = `version: 3
name: Sky
layers:
  - name: far
    parallaxX: 0.5
    repeatX: true
    repeatWidth: 640
`
	sceneV4 = `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v4.json
version: 4
name: Done
`
	cutsceneV1 = `version: 1
source: asset:cutscenes/intro.mp4
skippable: true
skipAfter: 1.5s
fit: cover
`
	projectV1 = `version: 1
name: Ward
id: dev.example.ward
appVersion: 0.1.0
window:
  width: 960
  height: 540
editor:
  plugins: [healthkit, local-ui]
`
)

func fixture() fstest.MapFS {
	return fstest.MapFS{
		"game.yaml":                     {Data: []byte(projectV1)},
		"scenes/hall.scene.yaml":        {Data: []byte(sceneV1)},
		"scenes/room.scene.yml":         {Data: []byte(sceneV2)},
		"scenes/sky.scene.yaml":         {Data: []byte(sceneV3)},
		"scenes/done.scene.yaml":        {Data: []byte(sceneV4)},
		"cutscenes/intro.cutscene.yaml": {Data: []byte(cutsceneV1)},
		"notes.yaml":                    {Data: []byte("version: 1\n")},
		"testdata/old.scene.yaml":       {Data: []byte("version: 0\n")},
		".cache/old.scene.yaml":         {Data: []byte("version: 0\n")},
		"_scratch/game.yaml":            {Data: []byte("version: 0\n")},
		"addons/inner/game.yaml":        {Data: []byte("version: 2\nname: Inner\nid: dev.example.inner\nappVersion: 1.0.0\nwindow: {width: 640, height: 360}\n")},
	}
}

func resolver(t *testing.T) migrate.ResolvePlugin {
	return func(name, plugin string) (string, error) {
		if name != "game.yaml" {
			t.Errorf("resolve called for %q", name)
		}
		if plugin == "healthkit" {
			return "example.com/healthkit", nil
		}
		return "example.com/ward", nil
	}
}

func TestPlanUpgradesFixtureProjectIdempotently(t *testing.T) {
	r, err := migrate.Builtin(resolver(t))
	if err != nil {
		t.Fatal(err)
	}
	fsys := fixture()
	results, err := r.Plan(fsys, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, res := range results {
		got = append(got, res.Name+" "+res.Format+" "+strconv.Itoa(res.From)+"->"+strconv.Itoa(res.To)+" "+map[bool]string{true: "changed", false: "same"}[res.Changed])
	}
	want := []string{
		"addons/inner/game.yaml project 2->2 same",
		"cutscenes/intro.cutscene.yaml cutscene 1->2 changed",
		"game.yaml project 1->2 changed",
		"scenes/done.scene.yaml scene 4->4 same",
		"scenes/hall.scene.yaml scene 1->4 changed",
		"scenes/room.scene.yml scene 2->4 changed",
		"scenes/sky.scene.yaml scene 3->4 changed",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Plan:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// byName holds the migrated files; files left as they were keep their authors' layout and are not canonical.
	byName := map[string][]byte{}
	for _, res := range results {
		if !res.Changed {
			continue
		}
		byName[res.Name] = res.Data
		fsys[res.Name] = &fstest.MapFile{Data: res.Data}
	}
	if s := string(byName["scenes/hall.scene.yaml"]); !strings.HasPrefix(s, sceneformat.SchemaCommentV4+"\nversion: 4\n") || !strings.Contains(s, "id: button") {
		t.Errorf("migrated hall scene:\n%s", s)
	}
	if s := string(byName["cutscenes/intro.cutscene.yaml"]); !strings.HasPrefix(s, cutscene.SchemaCommentV2+"\nversion: 2\n") || !strings.Contains(s, "source: asset:cutscenes/intro.mp4") {
		t.Errorf("migrated cutscene:\n%s", s)
	}
	p, err := project.Parse(byName["game.yaml"])
	if err != nil {
		t.Fatal(err)
	}
	if want := []project.Plugin{{Name: "healthkit", Module: "example.com/healthkit"}, {Name: "local-ui", Module: "example.com/ward"}}; !reflect.DeepEqual(p.Plugins, want) || strings.Contains(string(byName["game.yaml"]), "editor") {
		t.Errorf("migrated game.yaml plugins = %+v:\n%s", p.Plugins, byName["game.yaml"])
	}

	// A round trip through each format's parser and encoder changes nothing after migrating.
	for name, data := range byName {
		f, _ := r.Match(name)
		again, err := f.Canonical(data)
		if err != nil || string(again) != string(data) {
			t.Errorf("%s does not round-trip (%v):\n%s\nwant:\n%s", name, err, again, data)
		}
	}

	// A second run changes nothing.
	results, err = r.Plan(fsys, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, res := range results {
		if res.Changed || string(res.Data) != string(fsys[res.Name].Data) {
			t.Errorf("second run changed %s", res.Name)
		}
	}
}

func TestPlanPinsTargetsAndCollectsEveryFailure(t *testing.T) {
	r, err := migrate.Builtin(resolver(t))
	if err != nil {
		t.Fatal(err)
	}
	results, err := r.Plan(fixture(), map[string]int{"scene": 3, "cutscene": 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, res := range results {
		switch res.Name {
		case "scenes/hall.scene.yaml", "scenes/room.scene.yml":
			if !res.Changed || res.To != 3 {
				t.Errorf("%s: %+v, want upgraded to 3", res.Name, res)
			}
			if !strings.HasPrefix(string(res.Data), sceneformat.SchemaCommentV3+"\nversion: 3\n") {
				t.Errorf("%s:\n%s", res.Name, res.Data)
			}
		case "scenes/sky.scene.yaml", "scenes/done.scene.yaml", "cutscenes/intro.cutscene.yaml":
			if res.Changed {
				t.Errorf("%s changed though at or above its target", res.Name)
			}
		}
	}

	fsys := fixture()
	fsys["scenes/broken.scene.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nlayers: 3\n")}
	fsys["cutscenes/future.cutscene.yaml"] = &fstest.MapFile{Data: []byte("version: 9\n")}
	fsys["scenes/current.scene.yaml"] = &fstest.MapFile{Data: []byte("version: 4\nlayers: 3\n")}
	results, err = r.Plan(fsys, nil)
	if err == nil {
		t.Fatal("Plan succeeded with broken files")
	}
	for _, want := range []string{"scenes/broken.scene.yaml: scene version 4 after upgrading from version 1", "cutscenes/future.cutscene.yaml: cutscene version 9 is newer", "scenes/current.scene.yaml: scene version 4: "} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Plan error %q does not contain %q", err, want)
		}
	}
	if len(results) != 7 {
		t.Errorf("Plan returned %d results beside the failures, want 7", len(results))
	}

	if _, err := r.Plan(fixture(), map[string]int{"scene": 7}); err == nil {
		t.Error("Plan accepted an unreachable target")
	}
}

func TestFileHelpers(t *testing.T) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("a: 1\nb: 2\n"), &doc); err != nil {
		t.Fatal(err)
	}
	f := &migrate.File{Root: doc.Content[0]}
	f.Delete("a")
	f.Delete("missing")
	f.Set("b", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "3"})
	f.Set("c", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "x"})
	out, err := yaml.Marshal(f.Root)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "b: 3\nc: x\n" || f.Get("a") != nil {
		t.Fatalf("got %q", out)
	}
}

// replayV1LevelClear is the exact version 1 compact JSON golden recording from commit 985090432.
const replayV1LevelClear = `{"version":1,"seed":99537266,"rate":60,"actions":["left","right","jump","dash"],"axes":["move_x"],"total_steps":254,"events":[{"s":6,"p":[1],"a":[{"i":0,"v":1}]},{"s":39,"p":[0],"r":[1],"a":[{"i":0,"v":-1}]},{"s":50,"p":[1],"r":[0],"a":[{"i":0,"v":1}]},{"s":81,"r":[1],"a":[{"i":0,"v":0}]},{"s":85,"p":[2,3]},{"s":95,"r":[2,3]},{"s":101,"p":[3]},{"s":102,"r":[3]},{"s":105,"p":[1],"a":[{"i":0,"v":1}]},{"s":125,"p":[2]},{"s":133,"r":[2]},{"s":159,"p":[0],"a":[{"i":0,"v":0}]},{"s":165,"r":[0],"a":[{"i":0,"v":1}]},{"s":179,"p":[2]},{"s":195,"r":[2]},{"s":250,"r":[1],"a":[{"i":0,"v":0}]}]}`

func gzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestReplayV1GoldenMatchesV2Testdata(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("..", "..", "replay", "testdata", "level_clear.replay.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := migrate.Builtin(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := r.Migrate("recordings/level_clear.replay.json", []byte(replayV1LevelClear), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || res.Format != "replay" || res.From != 1 || res.To != 2 {
		t.Fatalf("Migrate = %+v", res)
	}
	if res.TargetName != "recordings/level_clear.replay.yaml" {
		t.Fatalf("TargetName = %q, want recordings/level_clear.replay.yaml", res.TargetName)
	}
	if string(res.Data) != string(want) {
		t.Fatalf("migrated replay differs from golden:\ngot:\n%s\nwant:\n%s", res.Data, want)
	}

	// Gzipped .replay.json.gz produces identical output and renames to .replay.yaml.
	gzRes, err := r.Migrate("recordings/level_clear.replay.json.gz", gzipBytes(t, []byte(replayV1LevelClear)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !gzRes.Changed || gzRes.TargetName != "recordings/level_clear.replay.yaml" || string(gzRes.Data) != string(want) {
		t.Fatalf("gzip Migrate = %+v", gzRes)
	}
}

func TestReplayV1GzipAndEdgeCases(t *testing.T) {
	r, err := migrate.Builtin(nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("minimal empty recording", func(t *testing.T) {
		res, err := r.Migrate("empty.replay.json", []byte(`{"version":1,"seed":0,"rate":60,"total_steps":0}`), nil)
		if err != nil {
			t.Fatal(err)
		}
		if !res.Changed || res.TargetName != "empty.replay.yaml" {
			t.Fatalf("res = %+v", res)
		}
		rec, err := replay.Decode(res.Data)
		if err != nil || rec.Seed != 0 || rec.Rate != 60 || rec.TotalSteps != 0 || len(rec.Events) != 0 {
			t.Fatalf("Decode = %+v, %v", rec, err)
		}
	})

	t.Run("max uint64 seed and step 0 with negative zero axis", func(t *testing.T) {
		raw := `{"version":1,"seed":18446744073709551615,"rate":30,"actions":["jump"],"axes":["move_x"],"total_steps":1,"events":[{"s":0,"p":[0],"a":[{"i":0,"v":-0.0}]}]}`
		res, err := r.Migrate("max.replay.yaml", []byte(raw), nil)
		if err != nil {
			t.Fatal(err)
		}
		if res.TargetName != "max.replay.yaml" {
			t.Fatalf("TargetName = %q, want max.replay.yaml", res.TargetName)
		}
		rec, err := replay.Decode(res.Data)
		if err != nil || rec.Seed != 18446744073709551615 || len(rec.Events) != 1 || rec.Events[0].Step != 0 || rec.Events[0].Axes[0].Value != 0 {
			t.Fatalf("Decode = %+v, %v\n%s", rec, err, res.Data)
		}
		if strings.Contains(string(res.Data), "-0") {
			t.Fatalf("negative zero leaked into canonical output:\n%s", res.Data)
		}
	})

	t.Run("gzipped .replay.json without .gz suffix", func(t *testing.T) {
		res, err := r.Migrate("packed.replay.json", gzipBytes(t, []byte(replayV1LevelClear)), nil)
		if err != nil {
			t.Fatal(err)
		}
		if !res.Changed || res.TargetName != "packed.replay.yaml" {
			t.Fatalf("res = %+v", res)
		}
	})

	t.Run("pinned at version 1 keeps valid v1 untouched and refuses invalid v1", func(t *testing.T) {
		res, err := r.Migrate("old.replay.json", []byte(replayV1LevelClear), map[string]int{"replay": 1})
		if err != nil || res.Changed || res.From != 1 || res.To != 1 || res.TargetName != "old.replay.json" || string(res.Data) != replayV1LevelClear {
			t.Fatalf("pinned valid v1 = %+v, %v", res, err)
		}
		if _, err := r.Migrate("bad.replay.json", []byte(`{"version":1,"seed":1,"rate":0,"total_steps":1}`), map[string]int{"replay": 1}); err == nil {
			t.Fatal("pinned invalid v1 succeeded")
		}
	})

	for _, tc := range []struct {
		name string
		file string
		data []byte
		want string
	}{
		{"unknown top-level field", "a.replay.json", []byte(`{"version":1,"seed":1,"rate":60,"total_steps":1,"extra":true}`), "extra"},
		{"v2 steps field in v1", "a.replay.json", []byte(`{"version":1,"seed":1,"rate":60,"total_steps":1,"steps":[]}`), "steps"},
		{"unknown event field", "a.replay.json", []byte(`{"version":1,"seed":1,"rate":60,"total_steps":2,"events":[{"s":0,"x":1}]}`), "x"},
		{"unknown axis field", "a.replay.json", []byte(`{"version":1,"seed":1,"rate":60,"axes":["x"],"total_steps":2,"events":[{"s":0,"a":[{"i":0,"v":1,"z":2}]}]}`), "z"},
		{"missing seed", "a.replay.json", []byte(`{"version":1,"rate":60,"total_steps":1}`), "missing seed"},
		{"missing total_steps", "a.replay.json", []byte(`{"version":1,"seed":1,"rate":60}`), "missing total_steps"},
		{"missing step s", "a.replay.json", []byte(`{"version":1,"seed":1,"rate":60,"actions":["a"],"total_steps":2,"events":[{"p":[0]}]}`), "missing s"},
		{"missing axis i", "a.replay.json", []byte(`{"version":1,"seed":1,"rate":60,"axes":["x"],"total_steps":2,"events":[{"s":0,"a":[{"v":1}]}]}`), "missing i"},
		{"missing axis v", "a.replay.json", []byte(`{"version":1,"seed":1,"rate":60,"axes":["x"],"total_steps":2,"events":[{"s":0,"a":[{"i":0}]}]}`), "missing v"},
		{"out of range action index", "a.replay.json", []byte(`{"version":1,"seed":1,"rate":60,"actions":["a"],"total_steps":2,"events":[{"s":0,"p":[2]}]}`), "out of range"},
		{"out of range axis index", "a.replay.json", []byte(`{"version":1,"seed":1,"rate":60,"axes":["x"],"total_steps":2,"events":[{"s":0,"a":[{"i":1,"v":0}]}]}`), "out of range"},
		{"duplicate action in step", "a.replay.json", []byte(`{"version":1,"seed":1,"rate":60,"actions":["a"],"total_steps":2,"events":[{"s":0,"p":[0],"r":[0]}]}`), "more than once"},
		{"non-increasing step", "a.replay.json", []byte(`{"version":1,"seed":1,"rate":60,"actions":["a"],"total_steps":5,"events":[{"s":2,"p":[0]},{"s":2,"r":[0]}]}`), "not after previous step"},
		{"zero rate", "a.replay.json", []byte(`{"version":1,"seed":1,"rate":0,"total_steps":1}`), "invalid rate"},
		{"negative total_steps", "a.replay.json", []byte(`{"version":1,"seed":1,"rate":60,"total_steps":-1}`), "invalid total_steps"},
		{"nan axis", "a.replay.yaml", []byte("version: 1\nseed: 1\nrate: 60\naxes: [x]\ntotal_steps: 2\nevents:\n  - {s: 0, a: [{i: 0, v: .nan}]}\n"), "non-finite"},
		{"inf axis", "a.replay.yaml", []byte("version: 1\nseed: 1\nrate: 60\naxes: [x]\ntotal_steps: 2\nevents:\n  - {s: 0, a: [{i: 0, v: .inf}]}\n"), "non-finite"},
		{"corrupt gzip", "a.replay.json.gz", []byte("not gzip"), "replay gzip"},
		{"gzipped v2 refused", "a.replay.json.gz", gzipBytes(t, []byte("version: 2\nseed: 1\nrate: 60\ntotal_steps: 0\n")), "gzip-compressed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := r.Migrate(tc.file, tc.data, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Migrate(%s) error = %v, want one containing %q", tc.name, err, tc.want)
			}
		})
	}
}

func TestRenameCollisionRefusedInPlan(t *testing.T) {
	r, err := migrate.Builtin(nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("destination already exists", func(t *testing.T) {
		fsys := fstest.MapFS{
			"replays/run.replay.json": {Data: []byte(replayV1LevelClear)},
			"replays/run.replay.yaml": {Data: []byte("version: 2\nseed: 1\nrate: 60\ntotal_steps: 0\n")},
		}
		if _, err := r.Plan(fsys, nil); err == nil || !strings.Contains(err.Error(), "destination already exists") {
			t.Fatalf("Plan error = %v, want destination already exists", err)
		}
	})
	t.Run("two files rename to same destination", func(t *testing.T) {
		fsys := fstest.MapFS{
			"replays/run.replay.json":    {Data: []byte(replayV1LevelClear)},
			"replays/run.replay.json.gz": {Data: gzipBytes(t, []byte(replayV1LevelClear))},
		}
		if _, err := r.Plan(fsys, nil); err == nil || !strings.Contains(err.Error(), "also migrates to replays/run.replay.yaml") {
			t.Fatalf("Plan error = %v, want duplicate destination error", err)
		}
	})
}

func TestAllBuiltinFormatsRoundTripAndIdempotency(t *testing.T) {
	r, err := migrate.Builtin(resolver(t))
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"game.yaml":                     {Data: []byte(projectV1)},
		"scenes/hall.scene.yaml":        {Data: []byte(sceneV1)},
		"cutscenes/intro.cutscene.yaml": {Data: []byte(cutsceneV1)},
		"replays/clear.replay.json":     {Data: []byte(replayV1LevelClear)},
		"replays/boss.replay.json.gz":   {Data: gzipBytes(t, []byte(`{"version":1,"seed":7,"rate":60,"actions":["jump"],"total_steps":5,"events":[{"s":1,"p":[0]}]}`))},
		"screens/hud.screen.yaml": {Data: []byte(`version: 1
name: hud
designWidth: 640
designHeight: 360
nodes:
  - id: title
    type: label
    sizeMode: fit_text
    height: 16
    textKey: hud.title
`)},
		"tilesets/cave.tileset.yaml": {Data: []byte(`version: 1
name: cave
tileWidth: 16
tileHeight: 16
image: tiles/cave.png
columns: 4
tileCount: 8
`)},
		"art/hero.png.import.yaml": {Data: []byte(`version: 1
image:
  filter: nearest
`)},
		"art/slime.png.source.yaml": {Data: []byte(`version: 1
kind: images
generator: pixel-gen
prompt: ice slime
files:
  - art\slime.png
`)},
		"mods/slime/mod.yaml": {Data: []byte(`manifestVersion: 1
id: com.example.slime
name: Slime Mod
version: 1.0.0
author: Example
entry: main.ts
gameVersion: ">=0.1.0"
`)},
	}

	results, err := r.Plan(fsys, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 10 {
		t.Fatalf("Plan returned %d results, want 10", len(results))
	}

	nextFS := fstest.MapFS{}
	for _, res := range results {
		if !res.Changed {
			t.Errorf("%s was not marked changed", res.Name)
		}
		// Canonical round-trip check.
		f, ok := r.Lookup(res.Format)
		if !ok {
			t.Fatalf("missing format %q", res.Format)
		}
		again, err := f.Canonical(res.Data)
		if err != nil || string(again) != string(res.Data) {
			t.Errorf("%s (%s) does not round-trip (%v):\n%s", res.Name, res.Format, err, res.Data)
		}
		nextFS[res.TargetName] = &fstest.MapFile{Data: res.Data}
	}

	// Verify format-specific transformations.
	if s := string(nextFS["art/slime.png.source.yaml"].Data); !strings.Contains(s, "art/slime.png") || strings.Contains(s, `\`) {
		t.Errorf("source migration did not normalize backslash path:\n%s", s)
	}
	if s := string(nextFS["mods/slime/mod.yaml"].Data); !strings.Contains(s, "manifestVersion: 2") || !strings.Contains(s, "version: 1.0.0") {
		t.Errorf("mod migration did not keep mod version and bump manifestVersion:\n%s", s)
	}
	if _, ok := nextFS["replays/clear.replay.yaml"]; !ok {
		t.Error("replays/clear.replay.json was not renamed to replays/clear.replay.yaml")
	}
	if _, ok := nextFS["replays/boss.replay.yaml"]; !ok {
		t.Error("replays/boss.replay.json.gz was not renamed to replays/boss.replay.yaml")
	}

	// Second run is a 100% idempotent no-op.
	second, err := r.Plan(nextFS, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 10 {
		t.Fatalf("second Plan returned %d results, want 10", len(second))
	}
	for _, res := range second {
		if res.Changed || res.TargetName != res.Name || string(res.Data) != string(nextFS[res.Name].Data) {
			t.Errorf("second run changed %s: %+v", res.Name, res)
		}
	}
}
