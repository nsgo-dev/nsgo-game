package scenemodel

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
)

const csgTextSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: title
        csg: {shape: text, text: NSGO, fontSize: 1, depth: 0.25, align: center, collision: true}
      - id: plaque
        csg: {collision: true}
        children:
          - id: slab
            csg: {shape: box, size: [3, 1, 0.4]}
          - id: engraving
            posZ: 0.2
            csg: {op: subtract, shape: text, text: "42", fontSize: 0.7, depth: 0.2, align: center}
`

// buildCSGText builds doc with assets and returns the collider triangles of every object that asks for one, by object ID.
func buildCSGText(t *testing.T, doc *sceneformat.SceneDoc, assets ModelResolver) map[string][]physics3d.Triangle {
	t.Helper()
	built, err := Build(doc, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	out := make(map[string][]physics3d.Triangle)
	for id, c := range built.CSGColliders {
		if len(c.Triangles) == 0 {
			t.Fatalf("%s: empty collider", id)
		}
		out[id] = c.Triangles
	}
	return out
}

func parseCSGText(t *testing.T, src string) *sceneformat.SceneDoc {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return doc
}

// TestCSGTextBuildsAndEngraves builds a text primitive on its own and one engraved into a box, and checks that every text field reaches the CSG cache key: two objects that differ only in one of them build different geometry, and an identical rebuild hits the cache.
func TestCSGTextBuildsAndEngraves(t *testing.T) {
	ClearCSGCache()
	doc := parseCSGText(t, csgTextSceneYAML)
	base := buildCSGText(t, doc, nil)
	if len(base) != 2 {
		t.Fatalf("colliders = %d, want title and plaque", len(base))
	}
	hits, misses := csgCacheStats()
	if hits != 0 || misses != 2 {
		t.Fatalf("first build: hits=%d misses=%d, want 0/2", hits, misses)
	}
	if again := buildCSGText(t, doc, nil); !reflect.DeepEqual(again, base) {
		t.Fatal("an identical rebuild produced different geometry")
	}
	if hits, misses = csgCacheStats(); hits != 2 || misses != 2 {
		t.Fatalf("identical rebuild: hits=%d misses=%d, want 2/2", hits, misses)
	}

	for _, tc := range []struct {
		name string
		edit func(c *sceneformat.CSGDoc)
	}{
		{"text", func(c *sceneformat.CSGDoc) { c.Text = "NSGP" }},
		{"fontSize", func(c *sceneformat.CSGDoc) { c.FontSize = 1.5 }},
		{"align", func(c *sceneformat.CSGDoc) { c.Align = "right" }},
		{"segments", func(c *sceneformat.CSGDoc) { c.Segments = 8 }},
		{"depth", func(c *sceneformat.CSGDoc) { c.Depth = 0.5 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edited := doc.Clone()
			tc.edit(edited.Layers[0].Objects[0].CSG)
			got := buildCSGText(t, edited, nil)
			if reflect.DeepEqual(got["title"], base["title"]) {
				t.Errorf("changing %s left the title's geometry unchanged", tc.name)
			}
			if !reflect.DeepEqual(got["plaque"], base["plaque"]) {
				t.Errorf("changing the title's %s changed the plaque", tc.name)
			}
		})
	}
	// Line spacing only shows on text with more than one line.
	twoLines := doc.Clone()
	twoLines.Layers[0].Objects[0].CSG.Text = "NS\nGO"
	defaultSpacing := buildCSGText(t, twoLines, nil)
	twoLines.Layers[0].Objects[0].CSG.LineSpacing = 2
	if reflect.DeepEqual(buildCSGText(t, twoLines, nil)["title"], defaultSpacing["title"]) {
		t.Error("changing lineSpacing left two-line text unchanged")
	}
}

// TestCSGTextFont builds text in a project font read through a BytesResolver, checks that the font file's bytes reach the cache key, and that a missing font or a rune the font cannot draw fails at a field of the text object.
func TestCSGTextFont(t *testing.T) {
	ClearCSGCache()
	const src = "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: title\n        csg: {shape: text, text: NSGO, font: fonts/Title.ttf, fontSize: 1, depth: 0.25, collision: true}\n"
	doc := parseCSGText(t, src)
	assets := func(font []byte) *Assets {
		return NewAssets(fstest.MapFS{"fonts/Title.ttf": &fstest.MapFile{Data: font}})
	}
	regular := buildCSGText(t, doc, assets(goregular.TTF))
	defaultFont := buildCSGText(t, parseCSGText(t, "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: title\n        csg: {shape: text, text: NSGO, fontSize: 1, depth: 0.25, collision: true}\n"), nil)
	if !reflect.DeepEqual(regular["title"], defaultFont["title"]) {
		t.Error("Go Regular read from the project builds different geometry from the default font")
	}
	// The same path with other bytes must not hit the entry the first font left in the cache.
	mono := buildCSGText(t, doc, assets(gomono.TTF))
	if reflect.DeepEqual(mono["title"], regular["title"]) {
		t.Error("a different font file at the same path built the same geometry")
	}

	for _, tc := range []struct {
		name   string
		src    string
		assets ModelResolver
		field  string
	}{
		{"missing font", src, NewAssets(fstest.MapFS{}), "font"},
		{"no BytesResolver", src, nil, "font"},
		{"not a font", src, assets([]byte("not a font")), "font"},
		{"rune the font cannot draw", "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: title\n        csg: {shape: text, text: \"中\", fontSize: 1, depth: 0.25}\n", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Build(parseCSGText(t, tc.src), scene3d.NewNode("root"), tc.assets)
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Build = %v, want a *sceneformat.FieldError", err)
			}
			want := []string{"layers", "0", "objects", "0", "csg"}
			if tc.field != "" {
				want = append(want, tc.field)
			}
			if !slices.Equal(fe.Path, want) {
				t.Errorf("FieldError.Path = %q, want %q", fe.Path, want)
			}
		})
	}
}
