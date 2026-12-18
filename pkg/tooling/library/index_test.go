package library_test

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
)

const testSum = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"

// v2Index is a version 2 index whose plugins list holds the plugin fields, one per line, so a case can replace or append one.
func v2Index(pluginFields string) string {
	return "version: 2\nplugins:\n  - name: healthkit\n    module: example.com/healthkit\n    version: 1.2.0\n    engine: '>=0.4.0 <0.5.0'\n    description: Health component.\n    license: MIT\n    manifestSHA256: " + testSum + "\n" + pluginFields
}

func TestIndexV2ReadsPluginsAndPackMetadata(t *testing.T) {
	data := []byte(v2Index("    tags: [gameplay, editor]\n    authors: [Jane Doe, Studio]\n    homepage: https://github.com/example/healthkit\n    icon: https://example.com/icon.png\n    screenshots: [https://example.com/ward.png, 'https://example.com/admit.png?size=2']\n") +
		"packs:\n  - {name: healthkit, kind: plugin, packVersion: 1.0.0, description: Turns healthkit on., license: MIT, authors: [Jane Doe], homepage: 'http://example.com/', icon: 'http://127.0.0.1:8080/icon.png', screenshots: ['https://example.com/a.png'], source: packs/healthkit, sha256: " + testSum + "}\n")
	idx, err := library.ParseIndex(data)
	if err != nil {
		t.Fatal(err)
	}
	want := library.PluginEntry{
		Name:           "healthkit",
		Module:         "example.com/healthkit",
		Version:        "1.2.0",
		Engine:         ">=0.4.0 <0.5.0",
		Description:    "Health component.",
		Tags:           []string{"gameplay", "editor"},
		License:        "MIT",
		Authors:        []string{"Jane Doe", "Studio"},
		Homepage:       "https://github.com/example/healthkit",
		Icon:           "https://example.com/icon.png",
		Screenshots:    []string{"https://example.com/ward.png", "https://example.com/admit.png?size=2"},
		ManifestSHA256: testSum,
	}
	if got, ok := idx.FindPlugin("healthkit"); !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("FindPlugin = %+v, %v; want %+v", got, ok, want)
	}
	if _, ok := idx.FindPlugin("other"); ok {
		t.Fatal("FindPlugin found a plugin the index does not list")
	}
	// A pack and a plugin may share a name: a plugin pack often turns on the plugin it is named after.
	if p, ok := idx.Find("healthkit"); !ok || p.Kind != "plugin" || p.Authors[0] != "Jane Doe" || p.Icon != "http://127.0.0.1:8080/icon.png" {
		t.Fatalf("Find = %+v, %v", p, ok)
	}

	out, err := library.EncodeIndex(idx)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(out, []byte(library.IndexSchemaCommentV2+"\nversion: 2\n")) {
		t.Fatalf("EncodeIndex of a version 2 index starts %q", out[:min(len(out), 100)])
	}
	again, err := library.ParseIndex(out)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, idx) {
		t.Fatalf("round trip changed the index:\n%+v\nwant\n%+v", again, idx)
	}
	if out2, err := library.EncodeIndex(again); err != nil || !bytes.Equal(out2, out) {
		t.Fatalf("encoding the round trip again changed the bytes (%v)", err)
	}
}

func TestEncodeIndexKeepsVersion1(t *testing.T) {
	idx, err := library.ParseIndex([]byte("version: 1\npacks:\n  - {name: tiles, kind: asset, packVersion: 1.0.0, description: Tiles., license: MIT, source: packs/tiles, sha256: " + testSum + "}\n"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := library.EncodeIndex(idx)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(out, []byte(library.IndexSchemaComment+"\nversion: 1\n")) {
		t.Fatalf("EncodeIndex of a version 1 index starts %q", out[:min(len(out), 100)])
	}
}

func TestIndexV1RefusesVersion2Fields(t *testing.T) {
	pack := func(fields string) string {
		return "version: 1\npacks:\n  - {name: tiles, kind: asset, packVersion: 1.0.0, description: Tiles., license: MIT, source: packs/tiles, sha256: " + testSum + fields + "}\n"
	}
	for name, c := range map[string]struct{ src, field string }{
		"plugins":     {strings.Replace(v2Index(""), "version: 2", "version: 1", 1), "plugins"},
		"authors":     {pack(", authors: [Jane]"), "packs[0].authors"},
		"homepage":    {pack(", homepage: 'https://example.com'"), "packs[0].homepage"},
		"icon":        {pack(", icon: 'https://example.com/i.png'"), "packs[0].icon"},
		"screenshots": {pack(", screenshots: ['https://example.com/s.png']"), "packs[0].screenshots"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := library.ParseIndex([]byte(c.src))
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != c.field || !strings.Contains(err.Error(), "version 2") {
				t.Fatalf("ParseIndex = %v; want a load error at %s asking for version 2", err, c.field)
			}
		})
	}
	// A version 1 index built in code is refused the same way rather than written as an index its own version cannot read.
	if _, err := library.EncodeIndex(&library.Index{Version: 1, Plugins: []library.PluginEntry{{Name: "a"}}}); err == nil {
		t.Fatal("EncodeIndex wrote a version 1 index with plugins")
	}
}

func TestParseIndexRefusesInvalidPlugins(t *testing.T) {
	replace := func(old, new string) string { return strings.Replace(v2Index(""), old, new, 1) }
	cases := map[string]struct{ src, field string }{
		"name":                {replace("name: healthkit", "name: HealthKit"), "plugins[0].name"},
		"module":              {replace("module: example.com/healthkit", "module: example.com/healthkit/"), "plugins[0].module"},
		"module v1 suffix":    {replace("module: example.com/healthkit", "module: example.com/healthkit/v1"), "plugins[0].module"},
		"version leading v":   {replace("version: 1.2.0", "version: v1.2.0"), "plugins[0].version"},
		"version partial":     {replace("version: 1.2.0", "version: '1.2'"), "plugins[0].version"},
		"version latest":      {replace("version: 1.2.0", "version: latest"), "plugins[0].version"},
		"version major 2":     {replace("version: 1.2.0", "version: 2.0.0"), "plugins[0].version"},
		"version under /v2":   {replace("module: example.com/healthkit", "module: example.com/healthkit/v2"), "plugins[0].version"},
		"engine":              {replace("engine: '>=0.4.0 <0.5.0'", "engine: '>=banana'"), "plugins[0].engine"},
		"engine empty":        {replace("engine: '>=0.4.0 <0.5.0'", "engine: ''"), "plugins[0].engine"},
		"description":         {replace("description: Health component.", "description: ''"), "plugins[0].description"},
		"description newline": {replace("description: Health component.", "description: \"a\\nb\""), "plugins[0].description"},
		"license":             {replace("license: MIT", "license: 'MIT;rm'"), "plugins[0].license"},
		"manifestSHA256":      {replace(testSum, strings.ToUpper(testSum)), "plugins[0].manifestSHA256"},
		"no manifestSHA256":   {replace("    manifestSHA256: "+testSum+"\n", ""), "plugins[0].manifestSHA256"},
		"tag":                 {v2Index("    tags: [Gameplay]\n"), "plugins[0].tags[0]"},
		"duplicate tag":       {v2Index("    tags: [a, a]\n"), "plugins[0].tags[1]"},
		"empty author":        {v2Index("    authors: ['']\n"), "plugins[0].authors[0]"},
		"duplicate author":    {v2Index("    authors: [Jane, Jane]\n"), "plugins[0].authors[1]"},
		"homepage scheme":     {v2Index("    homepage: 'ftp://example.com'\n"), "plugins[0].homepage"},
		"homepage user":       {v2Index("    homepage: 'https://me:pw@example.com'\n"), "plugins[0].homepage"},
		"homepage relative":   {v2Index("    homepage: docs/healthkit\n"), "plugins[0].homepage"},
		"icon http":           {v2Index("    icon: 'http://example.com/icon.png'\n"), "plugins[0].icon"},
		"icon fragment":       {v2Index("    icon: 'https://example.com/icon.png#x'\n"), "plugins[0].icon"},
		"screenshot space":    {v2Index("    screenshots: ['https://example.com/a b.png']\n"), "plugins[0].screenshots[0]"},
		"duplicate shot":      {v2Index("    screenshots: ['https://example.com/a.png', 'https://example.com/a.png']\n"), "plugins[0].screenshots[1]"},
		"duplicate name":      {v2Index("  - {name: healthkit, module: example.com/other, version: 1.0.0, engine: '*', description: D., license: MIT, manifestSHA256: " + testSum + "}\n"), "plugins[1].name"},
		"duplicate module":    {v2Index("  - {name: other, module: example.com/healthkit, version: 1.0.0, engine: '*', description: D., license: MIT, manifestSHA256: " + testSum + "}\n"), "plugins[1].module"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			idx, err := library.ParseIndex([]byte(c.src))
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != c.field {
				t.Fatalf("ParseIndex = %+v, %v; want a load error at %s", idx, err, c.field)
			}
		})
	}
	if _, err := library.ParseIndex([]byte(strings.Replace(replace("module: example.com/healthkit", "module: example.com/healthkit/v2"), "version: 1.2.0", "version: 2.0.0", 1) + "  - {name: tools, module: example.com/tools, version: 2.1.0+incompatible, engine: '*', description: D., license: MIT, manifestSHA256: " + testSum + "}\n")); err != nil {
		t.Fatalf("ParseIndex refused a module version matching its path: %v", err)
	}
	if _, err := library.ParseIndex([]byte(v2Index("    source: x\n"))); err == nil {
		t.Fatal("ParseIndex accepted an unknown plugin field")
	}
}

func TestSearchPlugins(t *testing.T) {
	idx, err := library.ParseIndex([]byte(`version: 2
plugins:
  - {name: navkit, module: example.com/navkit, version: 0.3.0, engine: '^0.4', description: Pathfinding helpers for crowds., tags: [ai], license: MIT, manifestSHA256: ` + testSum + `}
  - {name: healthkit, module: example.com/healthkit, version: 1.2.0, engine: '^0.4', description: Health component and ward panel., tags: [gameplay, editor], license: MIT, manifestSHA256: ` + testSum + `}
packs:
  - {name: ward-art, kind: asset, packVersion: 1.0.0, description: Ward sprites., license: CC0-1.0, source: a, sha256: ` + testSum + `}
`))
	if err != nil {
		t.Fatal(err)
	}
	names := func(es []library.PluginEntry) []string {
		var out []string
		for _, e := range es {
			out = append(out, e.Name)
		}
		return out
	}
	for _, c := range []struct {
		query string
		want  []string
	}{
		{"", []string{"healthkit", "navkit"}},
		{"WARD", []string{"healthkit"}},
		{"example.com/navkit", []string{"navkit"}},
		{"editor panel", []string{"healthkit"}},
		{"sprites", nil},
	} {
		if got := names(idx.SearchPlugins(c.query)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("SearchPlugins(%q) = %v, want %v", c.query, got, c.want)
		}
	}
	if got := idx.Search("", "ward"); len(got) != 1 || got[0].Name != "ward-art" {
		t.Fatalf("Search found %+v; packs and plugins are searched apart", got)
	}
}
