package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/cards/deck"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/farming"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/loot"
	"github.com/nsgo-dev/nsgo-game/pkg/match3"
	"github.com/nsgo-dev/nsgo-game/pkg/mergegame"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/modding/modtest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/remoteconfig"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d/navbake3d"
	"github.com/nsgo-dev/nsgo-game/pkg/placement"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/quest"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/rhythm"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/playtest"
	"github.com/nsgo-dev/nsgo-game/pkg/voxel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// root is the repository root, and published the directory of the published schemas, both relative to this package.
var (
	root      = filepath.Join("..", "..")
	published = filepath.Join("..", "..", "docs", "public", "schemas")
)

// sceneSchema returns the generated version 1 scene schema.
func sceneSchema(t testing.TB) *jsonschema.Schema {
	t.Helper()
	return schemaAt(t, sceneformat.SchemaURL)
}

// schemaAt returns the generated schema published at url.
func schemaAt(t testing.TB, url string) *jsonschema.Schema {
	t.Helper()
	files, err := generate(root)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	for _, f := range files {
		if f.schema.ID == url {
			return f.schema
		}
	}
	t.Fatalf("no schema for %s", url)
	return nil
}

// sceneSchemas returns the generated scene schemas keyed by the version they describe.
func sceneSchemas(t testing.TB) map[int]*jsonschema.Schema {
	t.Helper()
	return map[int]*jsonschema.Schema{
		1: schemaAt(t, sceneformat.SchemaURL),
		2: schemaAt(t, sceneformat.SchemaURLV2),
		3: schemaAt(t, sceneformat.SchemaURLV3),
		4: schemaAt(t, sceneformat.SchemaURLV4),
	}
}

// TestPublishedSchemasMatchGoTypes fails when a format's Go types change without the committed schema being regenerated.
func TestPublishedSchemasMatchGoTypes(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run([]string{"-root", root, "-out", published, "-check"}, &stdout, &stderr); err != nil {
		t.Fatalf("committed schemas are stale: %v", err)
	}
}

// TestKeptSchemasStayPublished checks that every schema gameschema no longer generates is still published under the address its $id names, since files already refer to it.
func TestKeptSchemasStayPublished(t *testing.T) {
	for _, name := range keptSchemas {
		data, err := os.ReadFile(filepath.Join(published, name))
		if err != nil {
			t.Error(err)
			continue
		}
		var doc struct {
			ID string `json:"$id"`
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Errorf("%s: %v", name, err)
		} else if want := "https://nsgo.games/schemas/" + name; doc.ID != want {
			t.Errorf("%s: $id is %q, want %q", name, doc.ID, want)
		}
	}
}

func TestWriteAndCheck(t *testing.T) {
	out := filepath.Join(t.TempDir(), "schemas")
	docs := filepath.Join(t.TempDir(), "docs.json")
	var stdout, stderr bytes.Buffer
	if err := run([]string{"-root", root, "-out", out, "-docs", docs, "-check"}, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "scene.v1.json is missing") || !strings.Contains(err.Error(), "docs.json is out of date") {
		t.Fatalf("-check of an empty directory: %v", err)
	}
	if err := run([]string{"-root", root, "-out", out, "-docs", docs}, &stdout, &stderr); err != nil {
		t.Fatalf("write: %v", err)
	}
	if !strings.Contains(stdout.String(), "scene.v1.json") || !strings.Contains(stdout.String(), docs) {
		t.Fatalf("write printed %q", stdout.String())
	}
	if err := run([]string{"-root", root, "-out", out, "-docs", docs, "-check"}, &stdout, &stderr); err != nil {
		t.Fatalf("-check after write: %v", err)
	}
	committed, err := os.ReadFile(filepath.Join(root, "pkg", "jsonschema", "schemadocs", "docs.json"))
	if err != nil {
		t.Fatal(err)
	}
	if written, err := os.ReadFile(docs); err != nil || !bytes.Equal(written, committed) {
		t.Fatalf("written docs.json differs from the committed one (%v)", err)
	}
	scene := filepath.Join(out, "scene.v1.json")
	data, err := os.ReadFile(scene)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scene, bytes.Replace(data, []byte(`"version"`), []byte(`"versions"`), 1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "old.v0.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err = run([]string{"-root", root, "-out", out, "-docs", docs, "-check"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "scene.v1.json differs") || !strings.Contains(err.Error(), "old.v0.json is not generated") {
		t.Fatalf("-check of edited schemas: %v", err)
	}
	if err := run([]string{"-out", out, "extra"}, &stdout, &stderr); err == nil {
		t.Fatal("run accepted a positional argument")
	}
	if err := run([]string{"-root", t.TempDir(), "-docs", docs}, &stdout, &stderr); err == nil {
		t.Fatal("run succeeded without the package sources")
	}
}

// TestDocsCoverEveryDocPackage checks that docs.json holds the doc comments of every package a format's schema is described from, including docPkgs, so a program built without the source tree can describe fields of aliased types such as modding.ModModule.
func TestDocsCoverEveryDocPackage(t *testing.T) {
	data, err := generateDocs(root)
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]map[string]string
	if err := json.Unmarshal(data, &all); err != nil {
		t.Fatal(err)
	}
	for _, f := range formats {
		for _, pkg := range append([]string{f.pkg}, f.docPkgs...) {
			if len(all[pkg]) == 0 {
				t.Errorf("%s: docs.json lacks the doc comments of %s", f.url, pkg)
			}
		}
	}
	for _, key := range []string{"ModModule.Name", "HostCapability.Doc"} {
		if all["modding/modsurface"][key] == "" {
			t.Errorf("docs.json lacks modding/modsurface %s", key)
		}
	}
}

func TestSceneSchemaShape(t *testing.T) {
	s := sceneSchema(t)
	if s.Schema != jsonschema.Draft07 || s.ID != sceneformat.SchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	version := s.Property("version")
	if version == nil || version.Const != int64(1) || !strings.Contains(version.Description, "CurrentVersion") {
		t.Fatalf("version property = %+v", version)
	}
	for _, key := range []string{"inherits", "overrides", "layerOverrides"} {
		if s.Property(key) != nil {
			t.Errorf("version 1 schema has the version 2 key %q", key)
		}
	}
	if obj := s.Definitions["ObjectDoc"]; obj == nil || obj.Property("scene") != nil || obj.Property("overrides") != nil {
		t.Errorf("version 1 ObjectDoc = %+v, want one without scene and overrides", obj)
	}
	if _, ok := s.Definitions["ObjectOverride"]; ok {
		t.Error("version 1 schema defines ObjectOverride")
	}
	if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("scene schema accepts unknown top-level keys")
	}
	for _, name := range []string{"CameraDoc", "CameraFollowDoc", "CameraDeadZoneDoc", "CameraShakeDoc", "BoundsDoc", "LayerDoc", "TilemapDoc", "ObjectDoc", "SpriteRef", "Point", "Rect", "Circle", "NavRegion2DComponent"} {
		def := s.Definitions[name]
		if def == nil || def.Description == "" {
			t.Fatalf("definition %s = %+v, want one with a description", name, def)
		}
		if b, ok := def.AdditionalProperties.Boolean(); !ok || b {
			t.Fatalf("definition %s accepts unknown keys", name)
		}
		for _, p := range def.Properties {
			if p.Schema.Description == "" {
				t.Errorf("%s.%s has no description", name, p.Name)
			}
		}
	}
	if cf := s.Definitions["CameraFollowDoc"]; cf == nil || cf.Property("offsetX") == nil || cf.Property("offsetY") == nil {
		t.Fatalf("version 1 CameraFollowDoc missing offsetX/offsetY: %+v", cf)
	}
	if tm := s.Definitions["TilemapDoc"]; tm == nil || tm.Property("offsetX") != nil || tm.Property("offsetY") != nil {
		t.Fatalf("version 1 TilemapDoc should omit version 3 offsetX/offsetY: %+v", tm)
	}
	if poly := s.Definitions["Polygon"]; poly == nil || poly.Description == "" || poly.Items == nil || poly.Items.Ref != "#/definitions/Point" {
		t.Fatalf("definition Polygon = %+v", poly)
	}
	for _, refDef := range []string{"ObjectRef", "SceneRef", "ResourceRef"} {
		def := s.Definitions[refDef]
		if def == nil || def.Description == "" || len(def.Types) != 1 || def.Types[0] != jsonschema.TypeString {
			t.Fatalf("definition %s = %+v, want string with description", refDef, def)
		}
	}
	if obj := s.Definitions["ObjectDoc"]; obj == nil || obj.Property("components").Property(sceneformat.NavRegion2DComponentName) == nil {
		t.Fatal("ObjectDoc.components missing navregion2d property")
	}
	navPts := s.Definitions["NavRegion2DComponent"].Property("points")
	if navPts == nil || navPts.Items == nil || navPts.Items.MinItems == nil || *navPts.Items.MinItems != 2 || navPts.Items.MaxItems == nil || *navPts.Items.MaxItems != 2 {
		t.Fatalf("NavRegion2DComponent.points items = %+v, want minItems=2 and maxItems=2", navPts)
	}
	badPointYAML := []byte("version: 1\nname: Bad\nlayers:\n  - name: world\n    objects:\n      - id: r1\n        components:\n          navregion2d:\n            version: 1\n            points: [[0, 0, 1], [10, 0], [10, 10]]\n")
	if err := s.ValidateYAML(badPointYAML); err == nil {
		t.Fatal("expected schema to reject 3-element point tuple in navregion2d.points")
	}
}

func TestSceneSchemaV2Shape(t *testing.T) {
	s := schemaAt(t, sceneformat.SchemaURLV2)
	if version := s.Property("version"); version == nil || version.Const != int64(2) {
		t.Fatalf("version property = %+v", version)
	}
	for _, key := range []string{"inherits", "overrides", "layerOverrides"} {
		if p := s.Property(key); p == nil || p.Description == "" {
			t.Errorf("version 2 schema property %q = %+v, want one with a description", key, p)
		}
	}
	if obj := s.Definitions["ObjectDoc"]; obj == nil || obj.Property("scene") == nil || obj.Property("overrides") == nil {
		t.Errorf("version 2 ObjectDoc = %+v, want one with scene and overrides", obj)
	}
	for _, name := range []string{"LayerDoc", "LayerOverride"} {
		def := s.Definitions[name]
		for _, key := range []string{"parallaxX", "parallaxY", "repeatX", "repeatY", "repeatWidth", "repeatHeight"} {
			if def != nil && def.Property(key) != nil {
				t.Errorf("version 2 %s has version 3 key %q", name, key)
			}
		}
	}
	for _, name := range []string{"ObjectOverride", "LayerOverride"} {
		def := s.Definitions[name]
		if def == nil || def.Description == "" {
			t.Fatalf("definition %s = %+v, want one with a description", name, def)
		}
		for _, p := range def.Properties {
			if p.Schema.Description == "" {
				t.Errorf("%s.%s has no description", name, p.Name)
			}
		}
	}
}

func TestSceneSchemaV3Shape(t *testing.T) {
	s := schemaAt(t, sceneformat.SchemaURLV3)
	if version := s.Property("version"); version == nil || version.Const != int64(3) {
		t.Fatalf("version property = %+v", version)
	}
	if s.Property("environment") != nil {
		t.Error("version 3 schema has version 4 key environment")
	}
	if obj := s.Definitions["ObjectDoc"]; obj != nil && (obj.Property("light") != nil || obj.Property("camera") != nil) {
		t.Error("version 3 ObjectDoc has version 4 light or camera key")
	}
	checkMeshOccluderSchema(t, s, false)
	for _, name := range []string{"LayerDoc", "LayerOverride"} {
		def := s.Definitions[name]
		if def == nil || def.Description == "" {
			t.Fatalf("definition %s = %+v, want one with a description", name, def)
		}
		for _, key := range []string{"parallaxX", "parallaxY", "repeatX", "repeatY", "repeatWidth", "repeatHeight"} {
			if p := def.Property(key); p == nil || p.Description == "" {
				t.Errorf("version 3 %s.%s = %+v, want one with a description", name, key, p)
			}
		}
	}
}

// checkMeshOccluderSchema checks that scene schema s's OccluderDoc offers the "mesh" mode and its model and node keys exactly when want is set, as Validate accepts them only from version 4.
func checkMeshOccluderSchema(t *testing.T, s *jsonschema.Schema, want bool) {
	t.Helper()
	occ := s.Definitions["OccluderDoc"]
	if occ == nil || occ.Property("mode") == nil {
		t.Fatalf("OccluderDoc = %+v, want one with mode", occ)
	}
	if got := slices.Contains(occ.Property("mode").Enum, any(string(sceneformat.OccluderMesh))); got != want {
		t.Errorf("OccluderDoc mode enum %v has mesh = %v, want %v", occ.Property("mode").Enum, got, want)
	}
	for _, key := range []string{"model", "node"} {
		if got := occ.Property(key) != nil; got != want {
			t.Errorf("OccluderDoc has %s = %v, want %v", key, got, want)
		}
	}
}

func TestSceneSchemaV4Shape(t *testing.T) {
	s := schemaAt(t, sceneformat.SchemaURLV4)
	if version := s.Property("version"); version == nil || version.Const != int64(sceneformat.CurrentVersion) {
		t.Fatalf("version property = %+v", version)
	}
	if p := s.Property("environment"); p == nil || p.Description == "" {
		t.Errorf("version 4 environment = %+v, want one with a description", p)
	}
	for _, name := range []string{"ObjectDoc", "ObjectOverride"} {
		def := s.Definitions[name]
		if def == nil {
			t.Fatalf("version 4 lacks %s", name)
		}
		for _, key := range []string{"light", "camera", "reflectionProbe", "lightProbeGrid", "fogVolume", "limits"} {
			if p := def.Property(key); p == nil || p.Description == "" {
				t.Errorf("version 4 %s.%s = %+v, want one with a description", name, key, p)
			}
		}
	}
	for _, name := range []string{"EnvironmentDoc", "SkyDoc", "FogDoc", "LightDoc", "Camera3DDoc", "ReflectionProbeDoc", "LightProbeGridDoc", "FogVolumeDoc", "TransformLimit"} {
		def := s.Definitions[name]
		if def == nil || def.Description == "" {
			t.Fatalf("version 4 definition %s = %+v, want one with a description", name, def)
		}
		for _, p := range def.Properties {
			if p.Schema.Description == "" {
				t.Errorf("version 4 %s.%s has no description", name, p.Name)
			}
		}
	}
	checkMeshOccluderSchema(t, s, true)
	badLimitsYAML := []byte("version: 4\nlayers:\n  - name: level\n    objects:\n      - id: crate\n        limits:\n          bogus: {min: 0}\n")
	if err := s.ValidateYAML(badLimitsYAML); err == nil {
		t.Fatal("version 4 schema accepted unknown limits property key")
	}
}

// TestSceneSchemaAcceptsTestdata checks every scene fixture, and its re-encoding, against the schema its version names.
func TestSceneSchemaAcceptsTestdata(t *testing.T) {
	schemas := sceneSchemas(t)
	var paths []string
	for _, pattern := range []string{"*.scene.yaml", "project/*.scene.yaml", "project/scenes/*.scene.yaml"} {
		matches, err := filepath.Glob(filepath.Join(root, "pkg", "sceneformat", "testdata", filepath.FromSlash(pattern)))
		if err != nil || len(matches) == 0 {
			t.Fatalf("no testdata scenes match %s (%v)", pattern, err)
		}
		paths = append(paths, matches...)
	}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := sceneformat.Parse(data)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		comment := sceneformat.SchemaCommentFor(doc.Version)
		if !bytes.HasPrefix(data, []byte(comment+"\n")) {
			t.Errorf("%s does not start with %q", p, comment)
		}
		s := schemas[doc.Version]
		if err := s.ValidateYAML(data); err != nil {
			t.Errorf("%s: %v", p, err)
		}
		encoded, err := sceneformat.Encode(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ValidateYAML(encoded); err != nil {
			t.Errorf("%s re-encoded: %v", p, err)
		}
	}
}

// TestSceneSchemaRefusesWhatParseRefuses checks that the schema flags, at the right path, the common mistakes in a scene file that Parse refuses.
func TestSceneSchemaRefusesWhatParseRefuses(t *testing.T) {
	s := sceneSchema(t)
	cases := map[string]struct {
		yaml  string
		issue string
	}{
		"unknown top-level key": {"version: 1\nnmae: x\n", `/nmae: unknown key "nmae"`},
		"unknown object key":    {"version: 1\nlayers: [{name: a, objects: [{id: o, colour: red}]}]\n", `/layers/0/objects/0/colour: unknown key`},
		"missing version":       {"name: x\n", `/: missing required key "version"`},
		"future version":        {"version: 5\n", "/version: 5 is not the allowed value 1"},
		"inherits in version 1": {"version: 1\ninherits: base.scene.yaml\n", `/inherits: unknown key "inherits"`},
		"layer without name":    {"version: 1\nlayers: [{order: 1}]\n", `/layers/0: missing required key "name"`},
		"bad space":             {"version: 1\nlayers: [{name: a, space: sky}]\n", `/layers/0/space: "sky" is not one of "world", "screen"`},
		"object without id":     {"version: 1\nlayers: [{name: a, objects: [{x: 1}]}]\n", `/layers/0/objects/0: missing required key "id"`},
		"alpha above 1":         {"version: 1\nlayers: [{name: a, objects: [{id: o, alpha: 1.5}]}]\n", "/layers/0/objects/0/alpha: 1.5 is greater than the maximum 1"},
		"zero zoom":             {"version: 1\ncamera: {zoom: 0}\n", "/camera/zoom: 0 is not greater than 0"},
		"empty bounds":          {"version: 1\ncamera: {bounds: {width: 0, height: 1}}\n", "/camera/bounds/width: 0 is not greater than 0"},
		"sprite without frame":  {"version: 1\nlayers: [{name: a, objects: [{id: o, sprite: {atlas: x}}]}]\n", `/layers/0/objects/0/sprite: missing required key "frame"`},
		"negative depth":        {"version: 1\nlayers: [{name: a, objects: [{id: o, depth: -1}]}]\n", "/layers/0/objects/0/depth: -1 is less than the minimum 0"},
		"string for number":     {"version: 1\nvirtualWidth: wide\n", `/virtualWidth: want number, got the string "wide"`},
		"fractional tile size":  {"version: 1\ntilemaps: {t: {tileWidth: 1.5}}\n", "/tilemaps/t/tileWidth: want integer, got the number 1.5"},
		"order overflows int":   {"version: 1\nlayers: [{name: a, order: 1e20}]\n", "/layers/0/order: 100000000000000000000 is greater than the maximum 9223372036854776000"},
		"tile overflows int":    {"version: 1\ntilemaps: {t: {data: [1e20]}}\n", "/tilemaps/t/data/0: 100000000000000000000 is greater than the maximum"},
		"connection arg list":   {"version: 1\nlayers: [{name: a, objects: [{id: b}]}]\nconnections: [{from: b, event: e, to: b, handler: h, args: {a: [1]}}]\n", "/connections/0/args/a: want boolean or number or string"},
		"connection no handler": {"version: 1\nlayers: [{name: a, objects: [{id: b}]}]\nconnections: [{from: b, event: e, to: b}]\n", `/connections/0: missing required key "handler"`},
		"x overflows float32":   {"version: 1\nlayers: [{name: a, objects: [{id: o, x: 1e39}]}]\n", "/layers/0/objects/0/x: 1e+39 is greater than the maximum 3.4028234663852886e+38"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := sceneformat.Parse([]byte(tc.yaml)); err == nil {
				t.Fatalf("Parse accepted %q", tc.yaml)
			}
			err := s.ValidateYAML([]byte(tc.yaml))
			var verr *jsonschema.ValidationError
			if !errors.As(err, &verr) {
				t.Fatalf("ValidateYAML = %v, want a *ValidationError", err)
			}
			if !strings.Contains(verr.Error(), tc.issue) {
				t.Fatalf("issues %q do not include %q", verr.Issues, tc.issue)
			}
		})
	}
}

// TestSceneSchemaRefusesRepeatedKeys checks that ValidateYAML refuses a key written twice in one mapping, as Parse and a language server do, rather than letting the later one win.
func TestSceneSchemaRefusesRepeatedKeys(t *testing.T) {
	data := []byte("version: 1\nname: a\nname: b\n")
	if _, err := sceneformat.Parse(data); err == nil {
		t.Fatal("Parse accepted a repeated key")
	}
	if err := sceneSchema(t).ValidateYAML(data); err == nil || !strings.Contains(err.Error(), `line 3: mapping key "name" already defined`) {
		t.Fatalf("ValidateYAML = %v", err)
	}
}

// FuzzSceneSchemaAcceptsEncodedScenes checks that every scene Encode writes validates against the published schema, so an editor never flags a file the engine saved.
func FuzzSceneSchemaAcceptsEncodedScenes(f *testing.F) {
	if data, err := os.ReadFile(filepath.Join(root, "pkg", "sceneformat", "testdata", "cave_room.scene.yaml")); err == nil {
		f.Add(data)
	}
	f.Add([]byte("version: 1\n"))
	f.Add([]byte("version: 1\nlayers: [{name: a, space: screen, visible: false, objects: [{id: o, alpha: 0, scaleX: -1, components: {c: {k: [1]}}}]}]\n"))
	f.Add([]byte("version: 1\ncamera: {zoom: 0.5, bounds: {width: 1, height: 2}}\ntilemaps: {g: {tileWidth: 1, tileHeight: 1, width: 1, height: 1, tileset: t, data: [0]}}\nlayers: [{name: a, tilemap: {ref: g}}, {name: b, tilemap: {source: m.tmj}}]\n"))
	f.Add([]byte("version: 2\ninherits: base.scene.yaml\noverrides: {o: {x: 1, alpha: 0.5}}\nlayerOverrides: {a: {order: 2}}\nlayers: [{name: b, objects: [{id: e, scene: enemy.scene.yaml, overrides: {body: {z: 1}}}]}]\n"))
	f.Add([]byte("version: 3\ninherits: base.scene.yaml\nlayerOverrides: {sky: {parallaxX: 0.5, parallaxY: 0.25, repeatX: true, repeatWidth: 320}}\nlayers: [{name: clouds, parallaxX: 0.5, parallaxY: 0, repeatX: true, repeatWidth: 160}]\n"))
	f.Add([]byte("version: 1\nlayers: [{name: a, objects: [{id: b}, {id: d}]}]\nconnections: [{from: b, event: e, to: d, handler: h, args: {s: 2.5, n: x, t: true}, once: true}]\n"))
	schemas := sceneSchemas(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		doc, err := sceneformat.Parse(data)
		if err != nil {
			return
		}
		encoded, err := sceneformat.Encode(doc)
		if err != nil {
			t.Fatalf("Encode of a parsed scene: %v", err)
		}
		if err := schemas[doc.Version].ValidateYAML(encoded); err != nil {
			t.Fatalf("schema refuses an encoded scene: %v\n%s", err, encoded)
		}
	})
}

func TestVoxelSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, voxel.SchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != voxel.SchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	if version := s.Property("version"); version == nil || version.Const != int64(voxel.FormatVersion) {
		t.Fatalf("version property = %+v", version)
	}
	if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("voxel schema accepts unknown top-level keys")
	}
	for _, name := range []string{"BlockDoc", "ChunkDoc"} {
		def := s.Definitions[name]
		if def == nil || def.Description == "" {
			t.Fatalf("definition %s = %+v, want one with a description", name, def)
		}
		if b, ok := def.AdditionalProperties.Boolean(); !ok || b {
			t.Fatalf("definition %s accepts unknown keys", name)
		}
		for _, p := range def.Properties {
			if p.Schema.Description == "" {
				t.Errorf("%s.%s has no description", name, p.Name)
			}
		}
	}

	reg := voxel.NewRegistry()
	stone := reg.MustRegister(voxel.BlockDef{Name: "stone"})
	glass := reg.MustRegister(voxel.BlockDef{Name: "glass", Transparent: true, MaterialID: 1})
	w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 4, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	w.FillBox(voxel.BlockCoord{}, voxel.BlockCoord{X: 3, Y: 0, Z: 3}, stone)
	w.SetBlock(voxel.BlockCoord{X: 1, Y: 1, Z: 1}, glass)

	data, err := voxel.SaveYAML(w, "Sample")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML(data); err != nil {
		t.Fatalf("voxel schema refused SaveYAML output: %v\n%s", err, data)
	}
	if err := s.ValidateYAML([]byte("version: 1\nchunkSize: 16\nunknownKey: true\n")); err == nil {
		t.Fatal("voxel schema accepted unknown top-level key")
	}
}

func TestL10nSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, l10n.SchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != l10n.SchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	if version := s.Property("version"); version == nil || version.Const != int64(l10n.StringTableVersion) {
		t.Fatalf("version property = %+v", version)
	}
	if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("l10n schema accepts unknown top-level keys")
	}
	def := s.Definitions["PluralForms"]
	if def == nil || def.Description == "" {
		t.Fatalf("definition PluralForms = %+v, want one with a description", def)
	}
	if b, ok := def.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("PluralForms accepts unknown plural categories")
	}
	for _, p := range def.Properties {
		if p.Schema.Description == "" {
			t.Errorf("PluralForms.%s has no description", p.Name)
		}
	}

	data, err := l10n.EncodeYAML(&l10n.StringTable{
		Version: l10n.StringTableVersion,
		Locale:  "en",
		Strings: map[string]string{"menu.play": "Play"},
		Plurals: map[string]l10n.PluralForms{
			"coins": {Zero: "No coins", One: "{count} coin", Other: "{count} coins"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML(data); err != nil {
		t.Fatalf("l10n schema refused EncodeYAML output: %v\n%s", err, data)
	}
	if err := s.ValidateYAML([]byte("version: 1\nlocale: en\nunknownKey: true\n")); err == nil {
		t.Fatal("l10n schema accepted unknown top-level key")
	}
	if err := s.ValidateYAML([]byte("version: 1\nlocale: en\nplurals:\n  coins:\n    singular: 1\n    other: n\n")); err == nil {
		t.Fatal("l10n schema accepted unknown plural category")
	}
}

func TestWorld3DSchemasShapeAndValidation(t *testing.T) {
	cases := []struct {
		name    string
		url     string
		version int
		defs    []string
		fixture string
		badYAML []string
	}{
		{
			name:    "terrain",
			url:     world3d.TerrainSchemaURL,
			version: world3d.TerrainFormatVersion,
			defs:    []string{"TerrainTriplanarDoc", "TerrainLayerDoc"},
			fixture: filepath.Join(root, "pkg", "world3d", "testdata", "alpine.terrain.yaml"),
			badYAML: []string{
				"version: 1\nunknownKey: true\nlayers: [{name: grass}]\n",
				"version: 1\nchunkSize: 0\nlayers: [{name: grass}]\n",
			},
		},
		{
			name:    "gridmap",
			url:     world3d.GridMapSchemaURL,
			version: world3d.GridMapFormatVersion,
			defs:    []string{"GridBoxDoc", "GridCellDoc"},
			fixture: filepath.Join(root, "pkg", "world3d", "testdata", "dungeon.gridmap.yaml"),
			badYAML: []string{
				"version: 1\nunknownKey: true\n",
				"version: 1\ncells: [{at: [0, 0, 0], tile: floor, orientation: 48}]\n",
			},
		},
		{
			name:    "foliage",
			url:     world3d.FoliageSchemaURL,
			version: world3d.FoliageFormatVersion,
			defs:    []string{"FoliageLayerDoc"},
			fixture: filepath.Join(root, "pkg", "world3d", "testdata", "meadow.foliage.yaml"),
			badYAML: []string{
				"version: 1\nunknownKey: true\nlayers: [{name: grass, mesh: grass.glb, density: 1}]\n",
				"version: 1\nlayers: [{name: grass, mesh: grass.glb, maxSlopeDeg: 95}]\n",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := schemaAt(t, tc.url)
			if s.Schema != jsonschema.Draft07 || s.ID != tc.url {
				t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
			}
			if version := s.Property("version"); version == nil || version.Const != int64(tc.version) {
				t.Fatalf("version property = %+v", version)
			}
			if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
				t.Fatalf("%s schema accepts unknown top-level keys", tc.name)
			}
			for _, p := range s.Properties {
				if p.Schema.Description == "" {
					t.Errorf("%s.%s has no description", tc.name, p.Name)
				}
			}
			for _, defName := range tc.defs {
				def := s.Definitions[defName]
				if def == nil || def.Description == "" {
					t.Fatalf("definition %s = %+v, want one with a description", defName, def)
				}
				if b, ok := def.AdditionalProperties.Boolean(); !ok || b {
					t.Fatalf("definition %s accepts unknown keys", defName)
				}
				for _, p := range def.Properties {
					if p.Schema.Description == "" {
						t.Errorf("%s.%s has no description", defName, p.Name)
					}
				}
			}
			data, err := os.ReadFile(tc.fixture)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.ValidateYAML(data); err != nil {
				t.Fatalf("%s schema refused %s: %v", tc.name, tc.fixture, err)
			}
			for _, bad := range tc.badYAML {
				if err := s.ValidateYAML([]byte(bad)); err == nil {
					t.Fatalf("%s schema accepted invalid YAML:\n%s", tc.name, bad)
				}
			}
		})
	}
}

func TestNavMeshSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, navbake3d.SchemaURL)
	if version := s.Property("version"); version == nil || version.Const != int64(navbake3d.FormatVersion) {
		t.Fatalf("version property = %+v", version)
	}
	if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("navmesh schema accepts unknown top-level keys")
	}
	data, err := os.ReadFile(filepath.Join(root, "pkg", "pathfind3d", "navbake3d", "testdata", "reference.navmesh.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML(data); err != nil {
		t.Fatalf("navmesh schema refused the reference bake: %v", err)
	}
	for _, bad := range []string{
		"version: 1\nunknownKey: true\n",
		"version: 2\nsettings: {}\n",
		"version: 1\nsettings: {cellSize: -1}\n",
		"version: 1\nmeshes: [{agent: {name: a, maxSlope: 90}}]\n",
	} {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("navmesh schema accepted invalid YAML:\n%s", bad)
		}
	}
}

func TestLightProbeGridSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, render3d.LightProbeGridSchemaURL)
	if version := s.Property("version"); version == nil || version.Const != int64(render3d.LightProbeGridVersion) {
		t.Fatalf("version property = %+v", version)
	}
	if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("lightprobes schema accepts unknown top-level keys")
	}
	data, err := os.ReadFile(filepath.Join(root, "pkg", "render3d", "testdata", "room.probes.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML(data); err != nil {
		t.Fatalf("lightprobes schema refused room.probes.yaml: %v", err)
	}
	for _, bad := range []string{
		"version: 1\nunknownKey: true\n",
		"version: 2\nboundsMin: [0, 0, 0]\nboundsMax: [1, 1, 1]\ncounts: [1, 1, 1]\nprobes: []\n",
	} {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("lightprobes schema accepted invalid YAML:\n%s", bad)
		}
	}
}

func TestProjectSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, project.SchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != project.SchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	if version := s.Property("version"); version == nil || version.Const != int64(project.CurrentVersion) {
		t.Fatalf("version property = %+v", version)
	}
	if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("project schema accepts unknown top-level keys")
	}
	for _, name := range []string{"Window", "Display", "Input", "Action", "Binding", "Rect", "Axis", "MotionAxis", "GamepadAxis", "Plugin", "CustomEffect"} {
		def := s.Definitions[name]
		if def == nil || def.Description == "" {
			t.Fatalf("definition %s = %+v, want one with a description", name, def)
		}
		if b, ok := def.AdditionalProperties.Boolean(); !ok || b {
			t.Fatalf("definition %s accepts unknown keys", name)
		}
		for _, p := range def.Properties {
			if p.Schema.Description == "" {
				t.Errorf("%s.%s has no description", name, p.Name)
			}
		}
	}
	if s.Property("editor") != nil {
		t.Fatal("project v2 schema still defines removed editor property")
	}
	if s.Property("plugins") == nil {
		t.Fatal("project v2 schema is missing plugins property")
	}
	for _, file := range []string{"game.yaml", "input_bindings.yaml"} {
		data, err := os.ReadFile(filepath.Join(root, "pkg", "project", "testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ValidateYAML(data); err != nil {
			t.Fatalf("project schema refused testdata/%s: %v", file, err)
		}
	}
	const head = "version: 2\nname: G\nid: dev.nsgo.g\nappVersion: 1.0.0\nwindow: {width: 640, height: 360}\n"
	validCustom := head + "audio:\n  buses:\n    - name: sfx\n      effects:\n        - custom:\n            type: dynakit.compressor\n            params: {thresholdDb: -18, ratio: 4, nested: {mode: peak}}\n"
	if err := s.ValidateYAML([]byte(validCustom)); err != nil {
		t.Fatalf("project schema refused valid custom bus effect: %v", err)
	}
	if err := s.ValidateYAML([]byte(head + "plugins: [{name: tidy}]\n")); err != nil {
		t.Fatalf("project schema refused script plugin without module: %v", err)
	}
	for name, src := range map[string]string{
		"unknown top-level key": head + "extra: true\n",
		"removed editor key":    head + "editor: {plugins: [health]}\n",
		"plugin empty module":   head + "plugins: [{name: health, module: ''}]\n",
		"plugin unknown key":    head + "plugins: [{name: health, module: example.com/h, version: v1.0.0}]\n",
		"unknown binding kind":  head + "input: {actions: [{name: a, bindings: [{kind: voice}]}]}\n",
		"unknown binding key":   head + "input: {actions: [{name: a, bindings: [{kind: key, key: space, extra: 1}]}]}\n",
		"unknown gamepad axis":  head + "input: {gamepadAxes: [{name: g, axis: triggerL}]}\n",
		"custom missing type":   head + "audio: {buses: [{name: sfx, effects: [{custom: {params: {ratio: 4}}}]}]}\n",
		"custom unknown field":  head + "audio: {buses: [{name: sfx, effects: [{custom: {type: dynakit.comp, extra: 1}}]}]}\n",
	} {
		if err := s.ValidateYAML([]byte(src)); err == nil {
			t.Fatalf("project schema accepted %s", name)
		}
	}
}

func TestBTSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, ai.BTSchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != ai.BTSchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	if version := s.Property("version"); version == nil || version.Const != int64(ai.BTFormatVersion) {
		t.Fatalf("version property = %+v", version)
	}
	if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("bt schema accepts unknown top-level keys")
	}
	for _, p := range s.Properties {
		if p.Schema.Description == "" {
			t.Errorf("BehaviorTreeDoc.%s has no description", p.Name)
		}
	}
	for _, defName := range []string{"BTBlackboardKeyDoc", "BTNodeDoc"} {
		def := s.Definitions[defName]
		if def == nil || def.Description == "" {
			t.Fatalf("definition %s = %+v, want one with a description", defName, def)
		}
		if b, ok := def.AdditionalProperties.Boolean(); !ok || b {
			t.Fatalf("definition %s accepts unknown keys", defName)
		}
		for _, p := range def.Properties {
			if p.Schema.Description == "" {
				t.Errorf("%s.%s has no description", defName, p.Name)
			}
		}
	}
	for _, name := range []string{"guard.bt.yaml", "patrol.bt.yaml"} {
		p := filepath.Join(root, "pkg", "ai", "testdata", "bt", name)
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ValidateYAML(data); err != nil {
			t.Fatalf("bt schema refused %s: %v", name, err)
		}
	}
	badDocs := []string{
		"version: 1\nunknownKey: true\nroot:\n  type: wait\n  duration: 1s\n",
		"version: 1\nroot:\n  type: teleport\n",
		"version: 1\nroot:\n  type: blackboard_condition\n  key: alert\n  op: approx\n  value: true\n",
		"version: 1\nroot:\n  type: blackboard_condition\n  key: alert\n  op: eq\n  value: true\n  abort: always\n",
		"version: 1\nblackboard:\n  - key: hp\n    type: map\nroot:\n  type: wait\n  duration: 1s\n",
		"version: 1\nroot:\n  type: action\n  action: attack\n  params:\n    nested:\n      a: 1\n",
	}
	for _, bad := range badDocs {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("bt schema accepted invalid YAML:\n%s", bad)
		}
	}
}
func TestStateTreeSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, ai.StateTreeSchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != ai.StateTreeSchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	if version := s.Property("version"); version == nil || version.Const != int64(ai.StateTreeFormatVersion) {
		t.Fatalf("version property = %+v", version)
	}
	if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("state tree schema accepts unknown top-level keys")
	}
	for _, p := range s.Properties {
		if p.Schema.Description == "" {
			t.Errorf("StateTreeDoc.%s has no description", p.Name)
		}
	}
	for _, defName := range []string{"BTBlackboardKeyDoc", "StateDoc", "StateConditionDoc", "StateTaskDoc", "StateTransitionDoc"} {
		def := s.Definitions[defName]
		if def == nil || def.Description == "" {
			t.Fatalf("definition %s = %+v, want one with a description", defName, def)
		}
		if b, ok := def.AdditionalProperties.Boolean(); !ok || b {
			t.Fatalf("definition %s accepts unknown keys", defName)
		}
		for _, p := range def.Properties {
			if p.Schema.Description == "" {
				t.Errorf("%s.%s has no description", defName, p.Name)
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(root, "pkg", "ai", "testdata", "statetree", "boss.statetree.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML(data); err != nil {
		t.Fatalf("state tree schema refused boss.statetree.yaml: %v", err)
	}
	for _, bad := range []string{
		"version: 1\nunknownKey: true\nstates:\n  - id: idle\n",
		"version: 2\nstates:\n  - id: idle\n",
		"version: 1\nstates: []\n",
		"version: 1\nstates:\n  - id: idle\n    select: best\n",
		"version: 1\nstates:\n  - id: idle\n    enter:\n      - {key: hp, op: between, value: 1}\n",
		"version: 1\nstates:\n  - id: idle\n    transitions:\n      - {trigger: timeout, to: idle}\n",
		"version: 1\nstates:\n  - id: idle\n    transitions:\n      - {trigger: completed, to: idle, delay: -1}\n",
	} {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("state tree schema accepted invalid YAML:\n%s", bad)
		}
	}
}

func TestCutsceneSchemasShapeAndValidation(t *testing.T) {
	s1 := schemaAt(t, cutscene.SchemaURL)
	if s1.Schema != jsonschema.Draft07 || s1.ID != cutscene.SchemaURL {
		t.Fatalf("v1 $schema %q, $id %q", s1.Schema, s1.ID)
	}
	if version := s1.Property("version"); version == nil || version.Const != int64(cutscene.MinVersion) {
		t.Fatalf("v1 version property = %+v", version)
	}
	for _, key := range []string{"kind", "scene", "length", "tracks"} {
		if s1.Property(key) != nil {
			t.Errorf("v1 cutscene schema has v2 key %q", key)
		}
	}
	if b, ok := s1.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("v1 cutscene schema accepts unknown top-level keys")
	}
	v1Data, err := os.ReadFile(filepath.Join(root, "pkg", "cutscene", "testdata", "intro.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s1.ValidateYAML(v1Data); err != nil {
		t.Fatalf("v1 schema refused intro.yaml: %v", err)
	}
	for _, bad := range []string{
		"version: 1\n",
		"version: 1\nsource: asset:a.mp4\nextra: true\n",
		"version: 1\nsource: asset:a.mp4\nkind: video\n",
		"version: 1\nsource: asset:a.mp4\nskipAfter: 2\n",
	} {
		if err := s1.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("v1 cutscene schema accepted invalid YAML:\n%s", bad)
		}
	}

	s2 := schemaAt(t, cutscene.SchemaURLV2)
	if s2.Schema != jsonschema.Draft07 || s2.ID != cutscene.SchemaURLV2 {
		t.Fatalf("v2 $schema %q, $id %q", s2.Schema, s2.ID)
	}
	if version := s2.Property("version"); version == nil || version.Const != int64(cutscene.CurrentVersion) {
		t.Fatalf("v2 version property = %+v", version)
	}
	if b, ok := s2.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("v2 cutscene schema accepts unknown top-level keys")
	}
	for _, p := range s2.Properties {
		if p.Schema.Description == "" {
			t.Errorf("Cutscene.%s has no description", p.Name)
		}
	}
	for _, name := range []string{"Track", "Clip", "Marker"} {
		def := s2.Definitions[name]
		if def == nil || def.Description == "" {
			t.Fatalf("definition %s = %+v, want one with a description", name, def)
		}
		if b, ok := def.AdditionalProperties.Boolean(); !ok || b {
			t.Fatalf("definition %s accepts unknown keys", name)
		}
		for _, p := range def.Properties {
			if p.Schema.Description == "" {
				t.Errorf("%s.%s has no description", name, p.Name)
			}
		}
	}
	v2Data, err := os.ReadFile(filepath.Join(root, "pkg", "cutscene", "testdata", "floor1_intro.cutscene.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(v2Data, []byte(cutscene.SchemaCommentV2+"\n")) {
		t.Fatalf("floor1_intro.cutscene.yaml does not start with %q", cutscene.SchemaCommentV2)
	}
	if err := s2.ValidateYAML(v2Data); err != nil {
		t.Fatalf("v2 schema refused floor1_intro.cutscene.yaml: %v", err)
	}
	v23DData, err := os.ReadFile(filepath.Join(root, "pkg", "cutscene", "testdata", "keep_intro_3d.cutscene.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(v23DData, []byte(cutscene.SchemaCommentV2+"\n")) {
		t.Fatalf("keep_intro_3d.cutscene.yaml does not start with %q", cutscene.SchemaCommentV2)
	}
	if err := s2.ValidateYAML(v23DData); err != nil {
		t.Fatalf("v2 schema refused keep_intro_3d.cutscene.yaml: %v", err)
	}
	if err := s1.ValidateYAML([]byte("version: 1\nsource: asset:a.mp4\nblendOut: 500ms\n")); err == nil {
		t.Fatal("v1 cutscene schema accepted blendOut")
	}
	extendedV2 := `version: 2
kind: timeline
length: 6s
tracks:
  - kind: signal
    markers:
      - at: 1s
        name: gate_open
        args:
          open: true
          count: 2
        onSkip: fire
  - kind: activation
    target: door
    clips:
      - start: 0s
        duration: 2s
  - kind: animation
    target: knight
    clips:
      - start: 1s
        duration: 2s
        animation: anims/wave.anim.yaml
        easeIn: 200ms
        easeOut: 200ms
        hold: true
  - kind: control
    clips:
      - start: 2s
        duration: 2s
        cutscene: cutscenes/sub.cutscene.yaml
      - start: 4s
        duration: 2s
        particles: particles/sparks.particles.yaml
      - start: 6s
        duration: 2s
        target: anvil
        offset: [0, 0.3, 0]
        particles3d: fx/sparks.particles3d.yaml
  - kind: parent
    target: cup
    clips:
      - start: 1s
        duration: 1s
        parent: hand
        hold: true
      - start: 2s
        duration: 1s
        parent: hand
        keepWorld: false
        pos: [0, -0.3, 0]
        euler: [0, 90, 0]
  - kind: driver
    target: wheel
    property: rotZ
    expr: "-cart.x / 0.5 + hub"
    vars:
      hub: "front-hub.rotY"
    clips:
      - start: 0s
        duration: 4s
        easeIn: 200ms
        easeOut: 200ms
        hold: true
  - kind: simulation
    clips:
      - start: 500ms
        duration: 2.5s
      - start: 3s
        duration: 2s
        hold: false
  - kind: ragdoll
    target: hips
    clips:
      - start: 1s
        duration: 3s
        easeIn: 150ms
        velocity: [0, 0, -1.5]
        hold: true
  - kind: mygame.lights
    clips:
      - start: 0s
        duration: 3s
        custom:
          intensity: 0.8
          color: '#ffcc88'
  - id: lamp_rides_cart
    kind: copy
    target: lamp
    clips:
      - id: ride
        start: 1s
        duration: 3s
        target: cart
        location: xz
        rotation: y
        scale: ""
        mix: add
        offset: [0, 1.5, 0]
        influence: 0.8
        easeIn: 500ms
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    clips:
      - {start: 0s, duration: 1s, target: footGoal, poleTarget: kneePole}
      - {start: 1s, duration: 1s, target: footGoal, pole: [0, 0.5, 1]}
`
	if err := s2.ValidateYAML([]byte(extendedV2)); err != nil {
		t.Fatalf("v2 schema refused extended cutscene YAML: %v", err)
	}
	for _, bad := range []string{
		"version: 2\nkind: audio\nlength: 5s\n",
		"version: 2\nkind: timeline\nlength: 5s\nunknownKey: true\n",
		"version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: \"\"\n",
		"version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: signal\n    markers:\n      - at: 1s\n        name: gate_open\n        onSkip: maybe\n",
		"version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: signal\n    markers:\n      - at: 1s\n        name: gate_open\n        args:\n          list: [1, 2]\n",
		"version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: dialogue\n    clips:\n      - start: 0s\n        duration: 1s\n        line: intro.01\n        text: inline\n",
		"version: 2\nkind: timeline\nlength: 5\n",
		"version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: copy\n    target: lamp\n    clips:\n      - start: 0s\n        duration: 1s\n        target: cart\n        location: xx\n",
		"version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: copy\n    target: lamp\n    clips:\n      - start: 0s\n        duration: 1s\n        target: cart\n        rotation: w\n",
		"version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: copy\n    target: lamp\n    clips:\n      - start: 0s\n        duration: 1s\n        target: cart\n        location: x\n        mix: multiply\n",
		"version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: copy\n    target: lamp\n    clips:\n      - start: 0s\n        duration: 1s\n        target: cart\n        location: x\n        influence: 0\n",
		"version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: copy\n    target: lamp\n    clips:\n      - start: 0s\n        duration: 1s\n        target: cart\n        location: x\n        influence: 1.5\n",
		"version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: ragdoll\n    target: hips\n    clips:\n      - start: 0s\n        duration: 1s\n        velocity: fast\n",
		"version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n    clips:\n      - {start: 0s, duration: 1s, target: footGoal, pole: [0, 0.5, 1], poleTarget: kneePole}\n",
	} {
		if err := s2.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("v2 cutscene schema accepted invalid YAML:\n%s", bad)
		}
	}
}
func TestPlaytestSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, playtest.SchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != playtest.SchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	if version := s.Property("version"); version == nil || version.Const != int64(playtest.CurrentVersion) {
		t.Fatalf("version property = %+v", version)
	}
	if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("playtest schema accepts unknown top-level keys")
	}
	for _, p := range s.Properties {
		if p.Schema.Description == "" {
			t.Errorf("Config.%s has no description", p.Name)
		}
	}
	for _, defName := range []string{"Scope", "Runs", "BotConfig", "Metric", "Measure", "Goal"} {
		def := s.Definitions[defName]
		if def == nil || def.Description == "" {
			t.Fatalf("definition %s = %+v, want one with a description", defName, def)
		}
		if b, ok := def.AdditionalProperties.Boolean(); !ok || b {
			t.Fatalf("definition %s accepts unknown keys", defName)
		}
		for _, p := range def.Properties {
			if p.Schema.Description == "" {
				t.Errorf("%s.%s has no description", defName, p.Name)
			}
		}
	}
	for _, fixture := range []string{
		"platformer.playtest.yaml",
		"rpg2d.playtest.yaml",
		"shmup2d.playtest.yaml",
		"puzzle2d.playtest.yaml",
		"cards2d.playtest.yaml",
	} {
		data, err := os.ReadFile(filepath.Join(root, "pkg", "tooling", "playtest", "testdata", fixture))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ValidateYAML(data); err != nil {
			t.Fatalf("playtest schema refused %s: %v", fixture, err)
		}
	}
	badDocs := []string{
		"version: 1\nunknownKey: true\nscope: {scene: level_01}\nruns: {count: 1}\nbot: {profile: platformer-runner}\n",
		"version: 2\nscope: {scene: level_01}\nruns: {count: 1}\nbot: {profile: platformer-runner}\n",
		"version: 1\nscope: {scene: level_01}\nruns: {count: -1}\nbot: {profile: platformer-runner}\n",
		"version: 1\nscope: {scene: level_01}\nruns: {count: 1}\nbot: {profile: platformer-runner, params: {nested: {a: 1}}}\n",
		"version: 1\nscope: {scene: level_01}\nruns: {count: 1}\nbot: {profile: platformer-runner}\nmetrics: [{name: m, measure: {kind: bogus, key: k}}]\n",
	}
	for _, bad := range badDocs {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("playtest schema accepted invalid YAML:\n%s", bad)
		}
	}
}

func TestScreenSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, gameui.ScreenSchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != gameui.ScreenSchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	if version := s.Property("version"); version == nil || version.Const != int64(gameui.ScreenMinVersion) {
		t.Fatalf("version property = %+v", version)
	}
	if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("screen schema accepts unknown top-level keys")
	}
	for _, p := range s.Properties {
		if p.Schema.Description == "" {
			t.Errorf("ScreenDoc.%s has no description", p.Name)
		}
	}
	for _, defName := range []string{"ScreenNodeDoc", "ScreenOffsetDoc", "ScreenPaddingDoc"} {
		def := s.Definitions[defName]
		if def == nil || def.Description == "" {
			t.Fatalf("definition %s = %+v, want one with a description", defName, def)
		}
		if b, ok := def.AdditionalProperties.Boolean(); !ok || b {
			t.Fatalf("definition %s accepts unknown keys", defName)
		}
		for _, p := range def.Properties {
			if p.Schema.Description == "" {
				t.Errorf("%s.%s has no description", defName, p.Name)
			}
		}
	}
	for _, name := range []string{"hud.screen.yaml", "pause.screen.yaml", "reconnect.screen.yaml"} {
		data, err := os.ReadFile(filepath.Join(root, "pkg", "gameui", "gamewidget", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ValidateYAML(data); err != nil {
			t.Fatalf("screen schema refused %s: %v", name, err)
		}
	}
	if err := s.ValidateYAML([]byte("version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: panel\n    type: image\n    sprite: art/ui/ui.atlas.json\n    spriteFrame: panel.png\n    scale: nine_slice\n    width: 320\n    height: 200\n")); err != nil {
		t.Fatalf("screen schema refused valid image node: %v", err)
	}
	if err := s.ValidateYAML([]byte("version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: hp\n    type: progress_bar\n    min: 0\n    max: 100\n    value: 80\n    background: '#2a1416'\n    fillColor: '#e04040'\n  - id: music\n    type: slider\n    textKey: options.music\n    min: 0\n    max: 1\n    step: 0.1\n    value: 0.5\n    focusOrder: 1\n  - id: subtitles\n    type: toggle\n    style: switch\n    checked: true\n    group: captions\n    textKey: options.subtitles\n    focusOrder: 2\n  - id: body\n    type: label\n    textKey: dialogue.body\n    wrap: word_smart\n    overrun: ellipsis\n    maxLines: 3\n")); err != nil {
		t.Fatalf("screen schema refused valid value/text nodes: %v", err)
	}
	if err := s.ValidateYAML([]byte("version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: radar\n    type: custom\n    kind: minimap\n    width: 64\n    height: 64\n    focusOrder: 1\n")); err != nil {
		t.Fatalf("screen schema refused valid custom node: %v", err)
	}
	badDocs := []string{
		"version: 1\ndesignWidth: 640\ndesignHeight: 360\nunknownKey: true\n",
		"version: 1\ndesignWidth: 0\ndesignHeight: 360\n",
		"version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: unknown\n",
		"version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: a\n    type: container\n    deviceClasses: [watch]\n",
		"version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: panel\n    type: image\n    sprite: art/ui/ui.atlas.json\n    scale: stretch\n",
		"version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: screens/parts/big_button.screen.yaml\n",
		"version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: sub\n    type: toggle\n    style: radio\n",
		"version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: vol\n    type: slider\n    step: -0.1\n",
		"version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: body\n    type: label\n    wrap: hyphenate\n",
		"version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: body\n    type: label\n    overrun: fade\n",
		"version: 1\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: body\n    type: label\n    maxLines: -1\n",
	}
	for _, bad := range badDocs {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("screen v1 schema accepted invalid YAML:\n%s", bad)
		}
	}

	s2 := schemaAt(t, gameui.ScreenSchemaURLV2)
	if s2.Schema != jsonschema.Draft07 || s2.ID != gameui.ScreenSchemaURLV2 {
		t.Fatalf("v2 $schema %q, $id %q", s2.Schema, s2.ID)
	}
	if version := s2.Property("version"); version == nil || version.Const != int64(gameui.ScreenFormatVersion) {
		t.Fatalf("v2 version property = %+v", version)
	}
	for _, defName := range []string{"ScreenNodeDoc", "ScreenNodeOverride", "ScreenOffsetDoc", "ScreenPaddingDoc"} {
		def := s2.Definitions[defName]
		if def == nil || def.Description == "" {
			t.Fatalf("v2 definition %s = %+v, want one with a description", defName, def)
		}
		if b, ok := def.AdditionalProperties.Boolean(); !ok || b {
			t.Fatalf("v2 definition %s accepts unknown keys", defName)
		}
		for _, p := range def.Properties {
			if p.Schema.Description == "" {
				t.Errorf("v2 %s.%s has no description", defName, p.Name)
			}
		}
	}
	fragData, err := os.ReadFile(filepath.Join(root, "pkg", "gameui", "gamewidget", "testdata", "menu_fragment.screen.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s2.ValidateYAML(fragData); err != nil {
		t.Fatalf("screen v2 schema refused menu_fragment.screen.yaml: %v", err)
	}
	if err := s2.ValidateYAML([]byte("version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: vol\n    screen: screens/parts/slider.screen.yaml\n    overrides:\n      ctrl:\n        min: 0\n        max: 10\n        step: 1\n        value: 5\n  - id: mode\n    screen: screens/parts/toggle.screen.yaml\n    overrides:\n      tog:\n        style: switch\n        checked: true\n        group: mode\n")); err != nil {
		t.Fatalf("screen v2 schema refused valid value-node overrides: %v", err)
	}
	badV2Docs := []string{
		"version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: screens/parts/btn.screen.yaml\n    overrides:\n      label:\n        type: button\n",
		"version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: screens/parts/btn.screen.yaml\n    overrides:\n      label:\n        children: []\n",
		"version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: play\n    screen: screens/parts/btn.screen.yaml\n    overrides:\n      label:\n        deviceClasses: [watch]\n",
		"version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: mode\n    screen: screens/parts/toggle.screen.yaml\n    overrides:\n      tog:\n        style: radio\n",
		"version: 2\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: vol\n    screen: screens/parts/slider.screen.yaml\n    overrides:\n      ctrl:\n        step: -1\n",
	}
	for _, bad := range badV2Docs {
		if err := s2.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("screen v2 schema accepted invalid YAML:\n%s", bad)
		}
	}
}
func TestStatesSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, animclip.StateMachineSchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != animclip.StateMachineSchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	if version := s.Property("version"); version == nil || version.Const != int64(animclip.StateMachineVersion) {
		t.Fatalf("version property = %+v", version)
	}
	if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("states schema accepts unknown top-level keys")
	}
	for _, p := range s.Properties {
		if p.Schema.Description == "" {
			t.Errorf("StateMachineDoc.%s has no description", p.Name)
		}
	}
	for _, defName := range []string{"ParamDoc", "StateDoc", "TransitionDoc"} {
		def := s.Definitions[defName]
		if def == nil || def.Description == "" {
			t.Fatalf("definition %s = %+v, want one with a description", defName, def)
		}
		if b, ok := def.AdditionalProperties.Boolean(); !ok || b {
			t.Fatalf("definition %s accepts unknown keys", defName)
		}
		for _, p := range def.Properties {
			if p.Schema.Description == "" {
				t.Errorf("%s.%s has no description", defName, p.Name)
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(root, "pkg", "animclip", "testdata", "knight.states.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML(data); err != nil {
		t.Fatalf("states schema refused testdata/knight.states.yaml: %v", err)
	}
	badDocs := []string{
		"version: 1\nentry: idle\nunknownKey: true\nstates:\n  - name: idle\n    clip: a.animation.yaml\n",
		"version: 1\nentry: idle\nparameters:\n  - name: x\n    type: string\nstates:\n  - name: idle\n    clip: a.animation.yaml\n",
		"version: 1\nentry: idle\nparameters:\n  - name: x\n    type: float\n    default: nope\nstates:\n  - name: idle\n    clip: a.animation.yaml\n",
	}
	for _, bad := range badDocs {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("states schema accepted invalid YAML:\n%s", bad)
		}
	}
}

func TestParticlesSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, particles.SchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != particles.SchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	if version := s.Property("version"); version == nil || version.Const != int64(particles.FormatVersion) {
		t.Fatalf("version property = %+v", version)
	}
	if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("particles schema accepts unknown top-level keys")
	}
	for _, p := range s.Properties {
		if p.Schema.Description == "" {
			t.Errorf("EmitterDoc.%s has no description", p.Name)
		}
	}
	for _, defName := range []string{"ShapeDoc", "BurstDoc", "FloatStopDoc", "ColorStopDoc", "CollisionDoc", "TrailDoc", "SubEmitterDoc", "EmitterFieldsDoc"} {
		def := s.Definitions[defName]
		if def == nil || def.Description == "" {
			t.Fatalf("definition %s = %+v, want one with a description", defName, def)
		}
		if b, ok := def.AdditionalProperties.Boolean(); !ok || b {
			t.Fatalf("definition %s accepts unknown keys", defName)
		}
		for _, p := range def.Properties {
			if p.Schema.Description == "" {
				t.Errorf("%s.%s has no description", defName, p.Name)
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(root, "pkg", "particles", "testdata", "sparks.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML(data); err != nil {
		t.Fatalf("particles schema refused sparks.yaml: %v", err)
	}
	for _, bad := range []string{
		"version: 1\nunknownKey: true\n",
		"version: 2\nrate: 10\n",
		"version: 1\nspace: universe\n",
		"version: 1\nshape:\n  kind: triangle\n",
		"version: 1\nsubEmitters:\n  - trigger: birth\n    config:\n      version: 1\n",
	} {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("particles schema accepted invalid YAML:\n%s", bad)
		}
	}
}

func TestParticles3DSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, particles.Schema3DURL)
	if s.Schema != jsonschema.Draft07 || s.ID != particles.Schema3DURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	if version := s.Property("version"); version == nil || version.Const != int64(particles.FormatVersion) {
		t.Fatalf("version property = %+v", version)
	}
	if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("particles3d schema accepts unknown top-level keys")
	}
	for _, p := range s.Properties {
		if p.Schema.Description == "" {
			t.Errorf("Emitter3DDoc.%s has no description", p.Name)
		}
	}
	for _, defName := range []string{
		"Vec3Doc", "QuatDoc", "Shape3DDoc", "Flipbook3DDoc", "SDFGrid3DDoc",
		"HeightGrid3DDoc", "Collider3DDoc", "VectorField3DDoc", "Attractor3DDoc",
		"Turbulence3DDoc", "Trail3DDoc", "SubEmitter3DDoc", "DrawPass3DDoc",
		"Emitter3DFieldsDoc",
	} {
		def := s.Definitions[defName]
		if def == nil || def.Description == "" {
			t.Fatalf("definition %s = %+v, want one with a description", defName, def)
		}
		if b, ok := def.AdditionalProperties.Boolean(); !ok || b {
			t.Fatalf("definition %s accepts unknown keys", defName)
		}
		for _, p := range def.Properties {
			if p.Schema.Description == "" {
				t.Errorf("%s.%s has no description", defName, p.Name)
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(root, "pkg", "particles", "testdata", "sparks3d.particles3d.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML(data); err != nil {
		t.Fatalf("particles3d schema refused sparks3d.particles3d.yaml: %v", err)
	}
	if _, err := particles.UnmarshalConfig3DYAML(data); err != nil {
		t.Fatalf("UnmarshalConfig3DYAML refused sparks3d.particles3d.yaml: %v", err)
	}
	for _, bad := range []string{
		"version: 1\nunknownKey: true\n",
		"version: 2\nrate: 10\n",
		"version: 1\nspace: galactic\n",
		"version: 1\nshape:\n  kind: pyramid\n",
		"version: 1\ntrail:\n  mode: spiral\n",
		"version: 1\ncolliders:\n  - kind: torus\n",
		"version: 1\nattractors:\n  - kind: cylinder\n",
		"version: 1\nsubEmitters:\n  - mode: invalid\n",
		"version: 1\nsubEmitters:\n  - mode: atEnd\n    config:\n      version: 1\n",
	} {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("particles3d schema accepted invalid YAML:\n%s", bad)
		}
	}
}

func TestPermissionsSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, editor.PermissionsSchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != editor.PermissionsSchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	if version := s.Property("version"); version == nil || version.Const != int64(editor.PermissionsVersion) {
		t.Fatalf("version property = %+v", version)
	}
	if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("permissions schema accepts unknown top-level keys")
	}
	for _, p := range s.Properties {
		if p.Schema.Description == "" {
			t.Errorf("PermissionsFile.%s has no description", p.Name)
		}
	}
	ruleDef := s.Definitions["PermissionRule"]
	if ruleDef == nil || ruleDef.Description == "" {
		t.Fatalf("definition PermissionRule = %+v, want one with description", ruleDef)
	}
	if b, ok := ruleDef.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("definition PermissionRule accepts unknown keys")
	}
	data, err := os.ReadFile(filepath.Join(root, "pkg", "editor", "testdata", "permissions.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML(data); err != nil {
		t.Fatalf("permissions schema refused testdata/permissions.yaml: %v", err)
	}
	for _, bad := range []string{
		"version: 1\nprofile: balanced\nunknownKey: true\nrules: []\n",
		"version: 2\nprofile: balanced\nrules: []\n",
		"version: 1\nprofile: reckless\nrules: []\n",
		"version: 1\nprofile: balanced\nrules:\n  - action: explode\n    patterns: ['**']\n    decision: deny\n",
		"version: 1\nprofile: balanced\nrules:\n  - action: edit\n    patterns: []\n    decision: allow\n",
		"version: 1\nprofile: balanced\nrules:\n  - action: edit\n    patterns: ['**']\n    decision: maybe\n",
	} {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("permissions schema accepted invalid YAML:\n%s", bad)
		}
	}
}
func TestModManifestSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, modding.SchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != modding.SchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	if mv := s.Property("manifestVersion"); mv == nil || mv.Const != int64(modding.MinManifestVersion) {
		t.Fatalf("manifestVersion property = %+v", mv)
	}
	if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("mod manifest schema accepts unknown top-level keys")
	}
	if s.Property("hostCapabilities") != nil {
		t.Fatal("mod manifest schema should not expose Go-only hostCapabilities key")
	}
	for _, p := range s.Properties {
		if p.Schema.Description == "" {
			t.Errorf("ModManifest.%s has no description", p.Name)
		}
	}
	caps := s.Property("capabilities")
	if caps == nil || len(caps.Types) != 1 || caps.Types[0] != jsonschema.TypeArray || caps.Items == nil || len(caps.Items.Types) != 1 || caps.Items.Types[0] != jsonschema.TypeString {
		t.Fatalf("capabilities property = %+v, want array of string", caps)
	}
	for _, sample := range []string{
		filepath.Join(root, "pkg", "modding", "testdata", "mods", "boss-rush", "mod.yaml"),
		filepath.Join(root, "pkg", "modding", "testdata", "mods", "loot-tracker", "mod.yaml"),
	} {
		data, err := os.ReadFile(sample)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ValidateYAML(data); err != nil {
			t.Fatalf("mod manifest schema refused %s: %v", sample, err)
		}
	}
	for _, bad := range []string{
		"manifestVersion: 2\nid: a\nname: A\nversion: 1.0.0\nentry: mod.ts\n",
		"manifestVersion: 1\nid: a\nname: A\nversion: 1.0.0\nentry: mod.ts\nunknownKey: true\n",
		"manifestVersion: 1\nid: a\nname: A\nversion: 1.0.0\nentry: mod.ts\ncapabilities: readState\n",
		"manifestVersion: 1\nid: a\nname: A\nversion: 1.0.0\nentry: mod.ts\ncapabilities: [123]\n",
	} {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("mod manifest schema accepted invalid YAML:\n%s", bad)
		}
	}
}

func TestRemindersSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, liveops.RemindersSchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != liveops.RemindersSchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	if version := s.Property("version"); version == nil || version.Const != int64(liveops.RemindersVersion) {
		t.Fatalf("version property = %+v", version)
	}
	if b, ok := s.AdditionalProperties.Boolean(); !ok || b {
		t.Fatal("reminders schema accepts unknown top-level keys")
	}
	for _, p := range s.Properties {
		if p.Schema.Description == "" {
			t.Errorf("RemindersConfig.%s has no description", p.Name)
		}
	}
	for _, defName := range []string{"QuietHours", "ReminderDef"} {
		def := s.Definitions[defName]
		if def == nil || def.Description == "" {
			t.Fatalf("definition %s = %+v, want one with description", defName, def)
		}
		if b, ok := def.AdditionalProperties.Boolean(); !ok || b {
			t.Fatalf("definition %s accepts unknown keys", defName)
		}
		for _, p := range def.Properties {
			if p.Schema.Description == "" {
				t.Errorf("%s.%s has no description", defName, p.Name)
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(root, "pkg", "online", "liveops", "testdata", "reminders.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML(data); err != nil {
		t.Fatalf("reminders schema refused testdata/reminders.yaml: %v", err)
	}
	for _, bad := range []string{
		"version: 1\nunknownKey: true\n",
		"version: 2\nreminders: []\n",
		"version: 1\nquietHours:\n  start: \"22:00\"\n",
		"version: 1\nreminders:\n  - id: daily\n    title: k\n    repeat: hourly\n",
		"version: 1\nreminders:\n  - id: daily\n    title: k\n    onOpen: snooze\n",
		"version: 1\nreminders:\n  - id: daily\n    title: k\n    weekday: funday\n",
	} {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("reminders schema accepted invalid YAML:\n%s", bad)
		}
	}
}

func TestAdsSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, liveops.AdsSchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != liveops.AdsSchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	if version := s.Property("version"); version == nil || version.Const != int64(liveops.AdsVersion) {
		t.Fatalf("version property = %+v", version)
	}
	data, err := os.ReadFile(filepath.Join(root, "pkg", "online", "liveops", "testdata", "ads.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML(data); err != nil {
		t.Fatalf("ads schema refused testdata/ads.yaml: %v", err)
	}
	encoded, err := liveops.EncodeAds(&liveops.AdsConfig{Version: liveops.AdsVersion, InterstitialInterval: 90 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML(encoded); err != nil {
		t.Fatalf("ads schema refused EncodeAds output %q: %v", encoded, err)
	}
	for _, bad := range []string{
		"version: 1\nunknownKey: true\n",
		"version: 2\n",
		"version: 1\ninterstitialCap: -1\n",
		"version: 1\ninterstitialInterval: 30\n",
		"version: 1\nplacements:\n  - name: revive\n    kind: popup\n    unitId: u\n",
		"version: 1\nplacements:\n  - name: revive\n    kind: rewarded\n",
		"version: 1\nplacements:\n  - name: revive\n    kind: rewarded\n    unitId: u\n    units:\n      wechat: wx-u\n",
		"version: 1\nplacements:\n  - name: revive\n    kind: rewarded\n    units:\n      wechat: \"\"\n",
		"version: 1\nplacements:\n  - name: menu\n    kind: banner\n    unitId: u\n    banner:\n      width: 0\n",
		"version: 1\nplacements:\n  - name: menu\n    kind: banner\n    unitId: u\n    banner:\n      left: -1\n      width: 300\n",
		"version: 1\nplacements:\n  - name: menu\n    kind: banner\n    unitId: u\n    banner:\n      width: 300\n      height: 100\n",
	} {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("ads schema accepted invalid YAML:\n%s", bad)
		}
	}
}

// TestAuthoredFormatSchemasValidateFixtures checks that the committed schema of every authored format this change published accepts its format's canonical testdata file, and that escaping what the Encode functions write validates too.
func TestAuthoredFormatSchemasValidateFixtures(t *testing.T) {
	cases := []struct {
		url  string
		file string
	}{
		{modding.WorkshopSchemaURL, "pkg/modding/testdata/workshop.yaml"},
		{modding.SurfaceSchemaURL, "pkg/modding/testdata/modkit.yaml"},
		{modtest.SchemaURL, "pkg/modding/modtest/testdata/boss-rush.test.yaml"},
		{hotreload.MaterialSchemaURL, "pkg/tooling/hotreload/testdata/crate.material.yaml"},
		{resource.SchemaURL, "pkg/resource/testdata/stone.material.yaml"},
		{resource.SchemaURL, "pkg/resource/testdata/features.material.yaml"},
		{resource.SchemaURL, "pkg/resource/testdata/default.buses.yaml"},
		{skeletal.SchemaURL, "pkg/skeletal/testdata/runner.skel.yaml"},
		{library.SchemaURL, "pkg/tooling/library/testdata/pack.yaml"},
		{library.IndexSchemaURL, "pkg/tooling/library/testdata/index.yaml"},
		{library.IndexSchemaURLV2, "pkg/tooling/library/testdata/index.v2.yaml"},
		{datatable.SchemaURL, "pkg/datatable/testdata/weapons.yaml"},
		{stats.SchemaURLV1, "pkg/stats/testdata/hero.yaml"},
		{stats.SchemaURLV2, "pkg/stats/testdata/effects_v2.yaml"},
		{inventory.SchemaURLV1, "pkg/inventory/testdata/items.yaml"},
		{inventory.SchemaURLV2, "pkg/inventory/testdata/content-updates.yaml"},
		{quest.SchemaURL, "pkg/quest/testdata/village.yaml"},
		{quest.SchemaURLV2, "pkg/quest/testdata/content-updates.yaml"},
		{loot.SchemaURL, "pkg/loot/testdata/chest.yaml"},
		{placement.SchemaURL, "pkg/placement/testdata/farm.yaml"},
		{placement.SchemaURL, "pkg/placement/testdata/hex.yaml"},
		{rhythm.SchemaURL, "pkg/rhythm/testdata/opening.beatmap.yaml"},
		{rhythm.ChartSchemaURL, "pkg/rhythm/testdata/opening-hard.chart.yaml"},
		{gameui.CreditsSchemaURL, "pkg/gameui/gamewidget/testdata/caverun.credits.yaml"},
		{input.RumblePatternSchemaURL, "pkg/input/testdata/explosion.rumble.yaml"},
	}
	for _, c := range cases {
		t.Run(filepath.Base(c.file), func(t *testing.T) {
			s := schemaAt(t, c.url)
			data, err := os.ReadFile(filepath.Join(root, c.file))
			if err != nil {
				t.Fatal(err)
			}
			if err := s.ValidateYAML(data); err != nil {
				t.Fatalf("%s refused %s: %v", c.url, c.file, err)
			}
		})
	}
}

// TestAuthoredSchemaDocsExamplesValidate checks that every YAML example in the File Formats entry of each format this change published validates against its schema, so the pages never show a file the schema would flag.
func TestAuthoredSchemaDocsExamplesValidate(t *testing.T) {
	entries := map[string]string{
		"modding#workshop":          modding.WorkshopSchemaURL,
		"modding#modkit":            modding.SurfaceSchemaURL,
		"modding/modtest":           modtest.SchemaURL,
		"tooling/hotreload":         hotreload.MaterialSchemaURL,
		"resource":                  resource.SchemaURL,
		"skeletal":                  skeletal.SchemaURL,
		"tooling/library":           library.SchemaURL,
		"tooling/library#index":     library.IndexSchemaURLV2,
		"datatable":                 datatable.SchemaURL,
		"stats":                     stats.SchemaURLV2,
		"inventory":                 inventory.SchemaURLV2,
		"quest":                     quest.SchemaURLV2,
		"loot":                      loot.SchemaURL,
		"placement":                 placement.SchemaURL,
		"rhythm":                    rhythm.SchemaURL,
		"rhythm#chart":              rhythm.ChartSchemaURL,
		"gameui/gamewidget#credits": gameui.CreditsSchemaURL,
		"input#rumble":              input.RumblePatternSchemaURL,
		"assets#groups":             assets.GroupsSchemaURL,
	}
	for _, lang := range []string{"en", "zh"} {
		data, err := os.ReadFile(filepath.Join(root, "docs", "public", lang, "formats.md"))
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := formattest.ParseEntries(data)
		if err != nil {
			t.Fatalf("docs/%s/formats.md: %v", lang, err)
		}
		for _, entry := range parsed {
			url, ok := entries[entry.ID]
			if !ok {
				continue
			}
			for i, block := range entry.Blocks {
				if block.Lang != "yaml" {
					continue
				}
				// An entry showing several versions names each example's schema in its first line, as the encoder writes it.
				url := url
				if first, _, _ := strings.Cut(string(block.Data), "\n"); strings.HasPrefix(first, "# yaml-language-server: $schema=") {
					url = strings.TrimPrefix(first, "# yaml-language-server: $schema=")
				}
				s := schemaAt(t, url)
				if err := s.ValidateYAML(block.Data); err != nil {
					t.Errorf("docs/%s/formats.md:%d: example %d of %s does not match %s: %v", lang, block.Line, i+1, entry.ID, url, err)
				}
			}
		}
	}
}

// TestResourceSchemaIsOneOfTheKinds checks that a resource schema selects its arm by type, so a material key in a curve file is refused and a file of any built-in kind is accepted.
func TestResourceSchemaIsOneOfTheKinds(t *testing.T) {
	s := schemaAt(t, resource.SchemaURL)
	if len(s.OneOf) != len(resource.Kinds()) {
		t.Fatalf("oneOf has %d arms, want one per built-in kind (%d)", len(s.OneOf), len(resource.Kinds()))
	}
	for _, bad := range []string{
		"type: curve\nversion: 1\nkeys: []\nblend: multiply\n",
		"type: material\nversion: 2\n",
		"type: unknown\nversion: 1\n",
	} {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("resource schema accepted invalid YAML:\n%s", bad)
		}
	}
}

// TestVersionedSchemasRefuseOlderAndNewerSections checks that a version 1 schema leaves out the sections version 2 added and that each schema allows only its own version.
func TestVersionedSchemasRefuseOlderAndNewerSections(t *testing.T) {
	questV1 := schemaAt(t, quest.SchemaURL)
	if questV1.Property("renamed") != nil || questV1.Property("retired") != nil {
		t.Fatal("quest v1 schema has the version 2 sections")
	}
	if err := questV1.ValidateYAML([]byte("version: 1\nquests: []\nrenamed: {}\n")); err == nil {
		t.Fatal("quest v1 schema accepted a version 2 section")
	}
	inventoryV1 := schemaAt(t, inventory.SchemaURLV1)
	if inventoryV1.Property("renamed") != nil || inventoryV1.Property("retired") != nil {
		t.Fatal("inventory v1 schema has the version 2 sections")
	}
	libraryV1 := schemaAt(t, library.IndexSchemaURL)
	if libraryV1.Property("plugins") != nil {
		t.Fatal("library index v1 schema has the version 2 plugins list")
	}
	if err := libraryV1.ValidateYAML([]byte("version: 1\npacks:\n  - {name: a, kind: asset, packVersion: 1.0.0, description: A., license: MIT, source: a, sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08, authors: [Jane]}\n")); err == nil {
		t.Fatal("library index v1 schema accepted a version 2 pack field")
	}
	for _, tc := range []struct {
		url  string
		text string
	}{
		{quest.SchemaURL, "version: 2\nquests: []\n"},
		{inventory.SchemaURLV1, "version: 2\nitems: []\n"},
		{inventory.SchemaURLV2, "version: 1\nitems: []\n"},
		{library.IndexSchemaURL, "version: 2\npacks: []\n"},
		{library.IndexSchemaURLV2, "version: 1\npacks: []\n"},
	} {
		if err := schemaAt(t, tc.url).ValidateYAML([]byte(tc.text)); err == nil {
			t.Fatalf("%s accepted the other version:\n%s", tc.url, tc.text)
		}
	}
}

// TestLootRangeSchemaAcceptsItsTwoForms checks that a loot range validates as an integer and as a min/max mapping, and not as a partial mapping.
func TestLootRangeSchemaAcceptsItsTwoForms(t *testing.T) {
	s := schemaAt(t, loot.SchemaURL)
	for _, good := range []string{
		"version: 1\ntables:\n  - name: t\n    rolls: 2\n    entries:\n      - item: sword\n        weight: 1\n",
		"version: 1\ntables:\n  - name: t\n    rolls: {min: 1, max: 3}\n    entries:\n      - item: sword\n        weight: 1\n",
	} {
		if err := s.ValidateYAML([]byte(good)); err != nil {
			t.Fatalf("loot schema refused %q: %v", good, err)
		}
	}
	bad := "version: 1\ntables:\n  - name: t\n    rolls: {min: 1}\n    entries:\n      - item: sword\n        weight: 1\n"
	if err := s.ValidateYAML([]byte(bad)); err == nil {
		t.Fatalf("loot schema accepted a partial range:\n%s", bad)
	}
}

func TestCardSetSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, deck.CardSetSchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != deck.CardSetSchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	if version := s.Property("version"); version == nil || version.Const != int64(deck.CardSetFormatVersion) {
		t.Fatalf("version property = %+v", version)
	}
	data, err := os.ReadFile(filepath.Join(root, "pkg", "cards", "deck", "testdata", "starter.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML(data); err != nil {
		t.Fatalf("card-set schema refused starter.yaml: %v", err)
	}
	for _, bad := range []string{
		"version: 1\ncards: []\nextra: true\n",
		"version: 2\ncards: []\n",
		"version: 1\ncards:\n  - name: card.strike\n",
		"version: 1\ncards:\n  - id: strike\n    cost: -1\n",
		"version: 1\ncards:\n  - id: strike\n    target: everyone\n",
		"version: 1\ncards:\n  - id: strike\n    effects: [{op: vanish}]\n",
		"version: 1\ncards:\n  - id: strike\n    flavour: Hits hard.\n",
		"version: 1\ncards:\n  - id: strike\n    attrs: {set: [core]}\n",
		"version: 1\ncards:\n  - id: strike\n    art: [art/strike.png]\n",
	} {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("card-set schema accepted invalid YAML:\n%s", bad)
		}
	}
}

func TestMatch3SchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, match3.SchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != match3.SchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	if version := s.Property("version"); version == nil || version.Const != int64(match3.FormatVersion) {
		t.Fatalf("version property = %+v", version)
	}
	for _, p := range s.Properties {
		if p.Schema.Description == "" {
			t.Errorf("match3 property %s has no description", p.Name)
		}
	}
	for _, rel := range []string{
		filepath.Join("pkg", "match3", "testdata", "level.yaml"),
		filepath.Join("pkg", "match3", "testdata", "layout.yaml"),
		filepath.Join("examples", "slidegem", "level.yaml"),
	} {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ValidateYAML(data); err != nil {
			t.Fatalf("match3 schema refused %s: %v", rel, err)
		}
	}
	for _, bad := range []string{
		"version: 1\nwidth: 6\nheight: 6\ncolors: [a, b, c]\nmoves: 10\ngoals: [{kind: score, target: 100}]\nunknownKey: true\n",
		"version: 2\nwidth: 6\nheight: 6\ncolors: [a, b, c]\nmoves: 10\ngoals: [{kind: score, target: 100}]\n",
		"version: 1\nwidth: 2\nheight: 6\ncolors: [a, b, c]\nmoves: 10\ngoals: [{kind: score, target: 100}]\n",
		"version: 1\nwidth: 6\nheight: 6\ncolors: [a, b]\nmoves: 10\ngoals: [{kind: score, target: 100}]\n",
		"version: 1\nwidth: 6\nheight: 6\ncolors: [a, b, c]\nmoves: 10\nblockers: [{x: 0, 'y': 0, kind: lava, hp: 1}]\ngoals: [{kind: score, target: 100}]\n",
		"version: 1\nwidth: 6\nheight: 6\ncolors: [a, b, c]\nmoves: 10\ngoals: [{kind: unknown, target: 100}]\n",
	} {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("match3 schema accepted invalid YAML:\n%s", bad)
		}
	}
}

func TestRemoteConfigSchemaShapeAndValidation(t *testing.T) {
	s := schemaAt(t, remoteconfig.SchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != remoteconfig.SchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	if version := s.Property("version"); version == nil || version.Const != int64(remoteconfig.FormatVersion) {
		t.Fatalf("version property = %+v", version)
	}
	data, err := os.ReadFile(filepath.Join(root, "pkg", "online", "liveops", "remoteconfig", "testdata", "remoteconfig.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML(data); err != nil {
		t.Fatalf("remoteconfig schema refused testdata/remoteconfig.yaml: %v", err)
	}
	for _, bad := range []string{
		"version: 1\nunknownKey: true\n",
		"version: 2\n",
		"version: 1\nserial: -1\n",
		"version: 1\nkeys:\n  - name: flag\n    type: object\n    default: true\n",
		"version: 1\nexperiments:\n  - id: ab\n    salt: s\n    variants:\n      - id: a\n        weight: 20000\n",
	} {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Fatalf("remoteconfig schema accepted invalid YAML:\n%s", bad)
		}
	}
}

func TestMergegameSchemasAcceptTestdataAndRefuseBadValues(t *testing.T) {
	cases := []struct {
		url, file string
		bad       []string
	}{
		{mergegame.SchemaURL, "chains", []string{
			"version: 1\nchains:\n  - id: plants\n    tiers:\n      - {id: seed, value: 1}\n",
			"version: 1\nchains:\n  - id: plants\n    tiers:\n      - {id: seed, value: -1}\n      - {id: tree, value: 2}\n",
		}},
		{mergegame.GeneratorsSchemaURL, "generators", []string{
			"version: 1\ngenerators:\n  - {chain: tools, tier: pouch, energy: 1, charges: 0, recharge: 1m0s, outputs: [{chain: plants, tier: seed, weight: 1}]}\n",
			"version: 1\ngenerators:\n  - {chain: tools, tier: pouch, energy: 1, charges: 1, recharge: 60, outputs: [{chain: plants, tier: seed, weight: 1}]}\n",
		}},
		{mergegame.OrdersSchemaURL, "orders", []string{
			"version: 1\norders:\n  - {id: a, level: 1, items: [{chain: plants, tier: seed, count: 0}], coins: 1, xp: 1}\n",
			"version: 2\norders:\n  - {id: a, level: 1, items: [{chain: plants, tier: seed, count: 1}], coins: 1, xp: 1}\n",
		}},
	}
	// Generate once: each generation parses every package's doc comments.
	files, err := generate(root)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	byURL := map[string]*jsonschema.Schema{}
	for _, f := range files {
		byURL[f.schema.ID] = f.schema
	}
	for _, c := range cases {
		s := byURL[c.url]
		if s == nil {
			t.Fatalf("no schema for %s", c.url)
		}
		if version := s.Property("version"); version == nil || version.Const != int64(1) {
			t.Fatalf("%s version property = %+v", c.file, version)
		}
		for _, p := range s.Properties {
			if p.Schema.Description == "" {
				t.Errorf("%s property %s has no description", c.file, p.Name)
			}
		}
		data, err := os.ReadFile(filepath.Join(root, "pkg", "mergegame", "testdata", c.file, "garden.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ValidateYAML(data); err != nil {
			t.Fatalf("%s schema refused its testdata: %v", c.file, err)
		}
		for _, bad := range c.bad {
			if err := s.ValidateYAML([]byte(bad)); err == nil {
				t.Errorf("%s schema accepted invalid YAML:\n%s", c.file, bad)
			}
		}
	}
}

func TestCropsSchemaAcceptsTestdataAndRefusesBadValues(t *testing.T) {
	s := schemaAt(t, farming.CropsSchemaURL)
	if version := s.Property("version"); version == nil || version.Const != int64(farming.CropsFormatVersion) {
		t.Fatalf("version property = %+v", version)
	}
	data, err := os.ReadFile(filepath.Join(root, "pkg", "farming", "testdata", "crops", "farm.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML(data); err != nil {
		t.Fatalf("crops schema refused testdata/crops/farm.yaml: %v", err)
	}
	for _, bad := range []string{
		"version: 1\ncrops: []\n",
		"version: 2\ncrops:\n  - {id: a, stages: 1, daysPerStage: 1}\n",
		"version: 1\ncrops:\n  - {id: a, stages: 0, daysPerStage: 1}\n",
		"version: 1\ncrops:\n  - {id: a, stages: 1}\n",
		"version: 1\ncrops:\n  - {id: a, stages: 1, daysPerStage: 1, yield: -1}\n",
		"version: 1\ncrops:\n  - {id: a, stages: 1, daysPerStage: 1, produce: red}\n",
	} {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Errorf("crops schema accepted invalid YAML:\n%s", bad)
		}
	}
}

func TestAssetGroupsSchemaAcceptsTestdataAndRefusesBadValues(t *testing.T) {
	files, err := generate(root)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	var s *jsonschema.Schema
	for _, f := range files {
		if f.schema.ID == assets.GroupsSchemaURL {
			s = f.schema
		}
	}
	if s == nil {
		t.Fatalf("no schema for %s", assets.GroupsSchemaURL)
	}
	data, err := os.ReadFile(filepath.Join(root, "pkg", "assets", "testdata", "groups.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML(data); err != nil {
		t.Fatalf("schema refused its testdata: %v", err)
	}
	for _, bad := range []string{
		"version: 2\ngroups:\n  - {name: ui, include: [ui/*]}\n",
		"version: 1\ngroups: []\n",
		"version: 1\ngroups:\n  - {name: ui}\n",
		"version: 1\ngroups:\n  - {name: '', include: [ui/*]}\n",
		"version: 1\ngroups:\n  - {name: ui, include: [ui/*], nope: true}\n",
	} {
		if err := s.ValidateYAML([]byte(bad)); err == nil {
			t.Errorf("schema accepted invalid YAML:\n%s", bad)
		}
	}
}
