package library_test

import (
	"bytes"
	"crypto/ed25519"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/library"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files under testdata/publish/")

func checkGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	p := filepath.Join("testdata", "publish", name)
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read golden %s: %v (run with -update to generate)", p, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s mismatch:\ngot:\n%s\nwant:\n%s", p, got, want)
	}
}

func ptr[T any](v T) *T { return &v }

func baseV1Index(t *testing.T) *library.Index {
	t.Helper()
	idx, err := library.ParseIndex([]byte(`version: 1
packs:
  - name: dungeon-tiles
    kind: asset
    packVersion: 1.0.0
    description: Stone tiles.
    tags: [2d, tiles]
    license: CC0-1.0
    source: packs/dungeon-tiles
    sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
`))
	if err != nil {
		t.Fatal(err)
	}
	return idx
}

func samplePackFS(version, desc, body string) fstest.MapFS {
	return fstest.MapFS{
		"pack.yaml": {Data: []byte("version: 1\nname: arcane-props\nkind: asset\npackVersion: " + version + "\ndescription: " + desc + "\nlicense: CC0-1.0\nfiles:\n  - runes.txt\n")},
		"runes.txt": {Data: []byte(body)},
	}
}

func samplePluginFS(manifestYAML, goMod string) fstest.MapFS {
	return fstest.MapFS{
		"plugin.yaml":            {Data: []byte(manifestYAML)},
		"go.mod":                 {Data: []byte(goMod)},
		"healthkit/healthkit.go": {Data: []byte("package healthkit\n")},
		"wardeditor/plugin.go":   {Data: []byte("package wardeditor\n")},
	}
}

const samplePluginYAML = `manifestVersion: 1
name: healthkit
module: example.com/healthkit
description: Health component, ward panel and admit tool.
license: MIT
authors: [Jane Doe]
repository: https://github.com/example/healthkit
engine: ">=0.4.0 <0.5.0"
api: 1
entries:
  runtime: example.com/healthkit/healthkit
  editor: example.com/healthkit/wardeditor
`

const samplePluginGoMod = "module example.com/healthkit\n\ngo 1.27.4\n"

func TestPublishPackGolden(t *testing.T) {
	base := baseV1Index(t)
	origBytes, err := library.EncodeIndex(base)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Adding a plain pack to a v1 index keeps version: 1 and inserts alphabetically before dungeon-tiles.
	tags := []string{"2d", "props"}
	resV1, err := library.PublishPack(base, samplePackFS("1.0.0", "Arcane runes and braziers.", "runes v1\n"), ".", library.PublishPackOptions{
		Source: "packs/arcane-props",
		Tags:   &tags,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resV1.Kind != "pack" || resV1.Name != "arcane-props" || resV1.Version != "1.0.0" || resV1.Updated || resV1.SignatureCleared {
		t.Fatalf("unexpected PublishResult: %+v", resV1)
	}
	checkGolden(t, "pack-v1.golden.yaml", resV1.Encoded)

	// PublishPack must not mutate the input index.
	afterOrig, err := library.EncodeIndex(base)
	if err != nil || !bytes.Equal(afterOrig, origBytes) {
		t.Fatalf("PublishPack mutated caller's index")
	}

	// Round trip must remain identical.
	parsed, err := library.ParseIndex(resV1.Encoded)
	if err != nil {
		t.Fatal(err)
	}
	if reEncoded, err := library.EncodeIndex(parsed); err != nil || !bytes.Equal(reEncoded, resV1.Encoded) {
		t.Fatalf("round-trip changed bytes (%v)", err)
	}

	// 2. Adding version 2 metadata bumps the index to version: 2.
	authors := []string{"Jane Doe"}
	shots := []string{"https://example.com/arcane-props/room.png"}
	resV2, err := library.PublishPack(resV1.Index, samplePackFS("1.0.0", "Arcane runes and braziers.", "runes v1\n"), ".", library.PublishPackOptions{
		Source:      "packs/arcane-props",
		Authors:     &authors,
		Homepage:    ptr("https://example.com/arcane-props"),
		Icon:        ptr("https://example.com/arcane-props/icon.png"),
		Screenshots: &shots,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resV2.Updated || resV2.Index.Version != library.IndexVersion {
		t.Fatalf("expected update and version 2: updated=%v version=%d", resV2.Updated, resV2.Index.Version)
	}
	checkGolden(t, "pack-v2.golden.yaml", resV2.Encoded)

	// 3. Updating pack version and content preserves untouched metadata fields.
	resUpd, err := library.PublishPack(resV2.Index, samplePackFS("1.1.0", "Arcane runes, braziers and altars.", "runes v2\n"), ".", library.PublishPackOptions{
		Source: "packs/arcane-props",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resUpd.Updated || resUpd.Version != "1.1.0" || resUpd.Digest == resV2.Digest {
		t.Fatalf("unexpected update result: %+v", resUpd)
	}
	checkGolden(t, "pack-update.golden.yaml", resUpd.Encoded)

	// 4. Explicit empty values clear optional metadata.
	empty := []string{}
	resClear, err := library.PublishPack(resUpd.Index, samplePackFS("1.1.0", "Arcane runes, braziers and altars.", "runes v2\n"), ".", library.PublishPackOptions{
		Source:      "packs/arcane-props",
		Tags:        &empty,
		Authors:     &empty,
		Homepage:    ptr(""),
		Icon:        ptr(""),
		Screenshots: &empty,
	})
	if err != nil {
		t.Fatal(err)
	}
	e, ok := resClear.Index.Find("arcane-props")
	if !ok || len(e.Tags) != 0 || len(e.Authors) != 0 || e.Homepage != "" || e.Icon != "" || len(e.Screenshots) != 0 {
		t.Fatalf("expected optional metadata cleared: %+v", e)
	}
}

func TestPublishPackSignatureHandling(t *testing.T) {
	rootKey, err := library.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	relKey, err := library.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	cert, err := library.Certify(rootKey, "example", relKey.Public().(ed25519.PublicKey), now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	fs1 := samplePackFS("1.0.0", "Arcane runes.", "runes v1\n")
	res, err := library.PublishPack(&library.Index{
		Version: library.IndexVersion,
		Publishers: []library.Publisher{{
			ID:   "example",
			Root: library.EncodePublicKey(rootKey.Public().(ed25519.PublicKey)),
		}},
	}, fs1, ".", library.PublishPackOptions{Source: "packs/arcane-props"})
	if err != nil {
		t.Fatal(err)
	}
	if err := library.SignEntry(&res.Index.Packs[0], relKey, cert, now); err != nil {
		t.Fatal(err)
	}

	// Updating only unsigned display metadata keeps the signature valid.
	tags := []string{"2d", "magic"}
	metaOnly, err := library.PublishPack(res.Index, fs1, ".", library.PublishPackOptions{
		Source:   "packs/arcane-props",
		Tags:     &tags,
		Homepage: ptr("https://example.com/arcane"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if metaOnly.SignatureCleared {
		t.Fatal("metadata-only update unexpectedly cleared signature")
	}
	lib := &library.Library{Index: metaOnly.Index, Location: "index.yaml"}
	if v, err := lib.Verify("arcane-props", nil, true); err != nil || !v.Signed || v.Publisher != "example" {
		t.Fatalf("signature broke on metadata-only update: %+v, %v", v, err)
	}

	// Updating pack content/version clears the stale signature.
	changed, err := library.PublishPack(metaOnly.Index, samplePackFS("1.1.0", "Arcane runes.", "runes v2\n"), ".", library.PublishPackOptions{
		Source: "packs/arcane-props",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !changed.SignatureCleared {
		t.Fatal("expected SignatureCleared when version and digest changed")
	}
	e, _ := changed.Index.Find("arcane-props")
	if e.Publisher != "" || e.Certificate != "" || e.Signature != "" {
		t.Fatalf("stale signature fields remained: %+v", e)
	}
}

func TestPublishPluginGolden(t *testing.T) {
	base := baseV1Index(t)
	pluginFS := samplePluginFS(samplePluginYAML, samplePluginGoMod)
	tags := []string{"gameplay", "editor"}
	shots := []string{"https://example.com/healthkit/ward.png"}

	res, err := library.PublishPlugin(base, pluginFS, ".", library.PublishPluginOptions{
		Version:     "1.2.0",
		Tags:        &tags,
		Icon:        ptr("https://example.com/healthkit/icon.png"),
		Screenshots: &shots,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Kind != "plugin" || res.Name != "healthkit" || res.Version != "1.2.0" || res.Target != "example.com/healthkit" || res.Updated {
		t.Fatalf("unexpected PublishResult: %+v", res)
	}
	if res.Index.Version != library.IndexVersion {
		t.Fatalf("version = %d, want %d", res.Index.Version, library.IndexVersion)
	}
	checkGolden(t, "plugin-v2.golden.yaml", res.Encoded)

	// Updating with a leading "v" strips it and preserves untouched tags/icon/screenshots.
	updatedManifest := strings.Replace(samplePluginYAML, "Health component, ward panel and admit tool.", "Health component, ward panel, admit tool and triage overlay.", 1)
	resUpd, err := library.PublishPlugin(res.Index, samplePluginFS(updatedManifest, samplePluginGoMod), ".", library.PublishPluginOptions{
		Version: "v1.3.0",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !resUpd.Updated || resUpd.Version != "1.3.0" || resUpd.Digest == res.Digest {
		t.Fatalf("unexpected plugin update: %+v", resUpd)
	}
	checkGolden(t, "plugin-update.golden.yaml", resUpd.Encoded)
}

func TestPublishValidationErrors(t *testing.T) {
	base := baseV1Index(t)

	if _, err := library.BuildPackEntry(nil, ".", library.PublishPackOptions{Source: "packs/a"}); err == nil {
		t.Error("expected error for nil fs.FS in BuildPackEntry")
	}
	if _, err := library.BuildPluginEntry(nil, ".", library.PublishPluginOptions{Version: "1.0.0"}); err == nil {
		t.Error("expected error for nil fs.FS in BuildPluginEntry")
	}

	// Pack with invalid source.
	if _, err := library.PublishPack(base, samplePackFS("1.0.0", "Desc.", "a\n"), ".", library.PublishPackOptions{Source: "../escape"}); err == nil {
		t.Error("expected error for escaping pack source")
	}
	if _, err := library.PublishPack(base, samplePackFS("1.0.0", "Desc.", "a\n"), ".", library.PublishPackOptions{Source: "http://example.com/pack"}); err == nil {
		t.Error("expected error for plain http non-loopback pack source")
	}

	// Pack with missing listed file.
	missingFileFS := fstest.MapFS{
		"pack.yaml": {Data: []byte("version: 1\nname: broken\nkind: asset\npackVersion: 1.0.0\ndescription: Missing file.\nlicense: MIT\nfiles:\n  - nope.txt\n")},
	}
	if _, err := library.PublishPack(base, missingFileFS, ".", library.PublishPackOptions{Source: "packs/broken"}); err == nil {
		t.Error("expected error for pack with missing file")
	}

	// Plugin validation cases.
	for name, tc := range map[string]struct {
		fs   fstest.MapFS
		opts library.PublishPluginOptions
		want string
	}{
		"missing go.mod": {
			fs: fstest.MapFS{
				"plugin.yaml":            {Data: []byte(samplePluginYAML)},
				"healthkit/healthkit.go": {Data: []byte("package healthkit\n")},
				"wardeditor/plugin.go":   {Data: []byte("package wardeditor\n")},
			},
			opts: library.PublishPluginOptions{Version: "1.0.0"},
			want: "go.mod",
		},
		"mismatched go.mod": {
			fs:   samplePluginFS(samplePluginYAML, "module example.com/other\n\ngo 1.27.4\n"),
			opts: library.PublishPluginOptions{Version: "1.0.0"},
			want: "declares module",
		},
		"missing entry dir": {
			fs: fstest.MapFS{
				"plugin.yaml":            {Data: []byte(samplePluginYAML)},
				"go.mod":                 {Data: []byte(samplePluginGoMod)},
				"healthkit/healthkit.go": {Data: []byte("package healthkit\n")},
			},
			opts: library.PublishPluginOptions{Version: "1.0.0"},
			want: "wardeditor",
		},
		"missing description": {
			fs:   samplePluginFS(strings.Replace(samplePluginYAML, "description: Health component, ward panel and admit tool.\n", "", 1), samplePluginGoMod),
			opts: library.PublishPluginOptions{Version: "1.0.0"},
			want: "description is required",
		},
		"missing license": {
			fs:   samplePluginFS(strings.Replace(samplePluginYAML, "license: MIT\n", "", 1), samplePluginGoMod),
			opts: library.PublishPluginOptions{Version: "1.0.0"},
			want: "license is required",
		},
		"missing version": {
			fs:   samplePluginFS(samplePluginYAML, samplePluginGoMod),
			opts: library.PublishPluginOptions{},
			want: "version is required",
		},
		"major version mismatch": {
			fs:   samplePluginFS(samplePluginYAML, samplePluginGoMod),
			opts: library.PublishPluginOptions{Version: "2.0.0"},
			want: "does not belong to module",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := library.PublishPlugin(base, tc.fs, ".", tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("PublishPlugin = %v, want error containing %q", err, tc.want)
			}
		})
	}

	// Duplicate module under a different plugin name is refused.
	first, err := library.PublishPlugin(base, samplePluginFS(samplePluginYAML, samplePluginGoMod), ".", library.PublishPluginOptions{Version: "1.2.0"})
	if err != nil {
		t.Fatal(err)
	}
	renamed := strings.Replace(samplePluginYAML, "name: healthkit", "name: medkit", 1)
	if _, err := library.PublishPlugin(first.Index, samplePluginFS(renamed, samplePluginGoMod), ".", library.PublishPluginOptions{Version: "1.2.0"}); err == nil || !strings.Contains(err.Error(), "listed twice") {
		t.Fatalf("duplicate module under new name = %v, want listed twice", err)
	}
}
