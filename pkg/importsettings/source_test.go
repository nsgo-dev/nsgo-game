package importsettings_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
)

func TestAssetSourceRoundTripAndValidation(t *testing.T) {
	seed := int64(81515)
	src := &importsettings.AssetSource{
		Version:       importsettings.AssetSourceVersion,
		Generator:     "pixel-gen",
		Model:         "pixflux-1",
		Prompt:        "ice slime, 16 px pixel art, 4-colour shading, 1 px dark outline, facing right",
		Seed:          &seed,
		References:    []string{"art/characters/slime.png", "brief.yaml#art"},
		License:       "pixellab-commercial-1.2",
		CommercialUse: true,
		ApprovedBy:    "kim",
	}
	raw, err := importsettings.EncodeAssetSource(src)
	if err != nil {
		t.Fatalf("EncodeAssetSource: %v", err)
	}
	if !strings.HasPrefix(string(raw), importsettings.AssetSourceSchemaComment+"\n") {
		t.Fatalf("encoded source missing schema comment:\n%s", raw)
	}
	parsed, err := importsettings.ParseAssetSource(raw)
	if err != nil {
		t.Fatalf("ParseAssetSource: %v", err)
	}
	again, err := importsettings.EncodeAssetSource(parsed)
	if err != nil {
		t.Fatalf("re-encode: %v", err)
	}
	if !bytes.Equal(raw, again) {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", again, raw)
	}
	if importsettings.IsUnknownLicense(parsed.License) {
		t.Fatalf("expected %q to be a known license", parsed.License)
	}
}

func TestAssetSourceUnknownLicenseAndErrors(t *testing.T) {
	for _, lic := range []string{"", "unknown", "Unknown", "NONE", "NOASSERTION", "tbd"} {
		if !importsettings.IsUnknownLicense(lic) {
			t.Errorf("IsUnknownLicense(%q) = false, want true", lic)
		}
	}
	for _, lic := range []string{"CC0-1.0", "pixellab-commercial-1.2", "LicenseRef-Studio"} {
		if importsettings.IsUnknownLicense(lic) {
			t.Errorf("IsUnknownLicense(%q) = true, want false", lic)
		}
	}

	// Unknown license must still parse so release/credits checks can report and block it.
	parsed, err := importsettings.ParseAssetSource([]byte("version: 1\ngenerator: sfx-gen\nprompt: torch flicker\nlicense: unknown\ncommercialUse: false\n"))
	if err != nil {
		t.Fatalf("ParseAssetSource with unknown license failed: %v", err)
	}
	if !importsettings.IsUnknownLicense(parsed.License) {
		t.Fatalf("expected parsed license %q to be unknown", parsed.License)
	}

	// Unknown field, anchors, duplicate keys, missing required fields are refused.
	badCases := []struct {
		name string
		yaml string
		want string
	}{
		{"unknown field", "version: 1\ngenerator: pixel-gen\nprompt: slime\nextra: 1\n", "extra"},
		{"missing version", "generator: pixel-gen\nprompt: slime\n", "version"},
		{"future version", "version: 3\ngenerator: pixel-gen\nprompt: slime\n", "version"},
		{"missing generator", "version: 1\nprompt: slime\n", "generator"},
		{"missing prompt", "version: 1\ngenerator: pixel-gen\n", "prompt"},
		{"duplicate key", "version: 1\ngenerator: a\ngenerator: b\nprompt: x\n", "already defined"},
		{"anchor", "version: 1\ngenerator: &g pixel-gen\nprompt: *g\n", "anchor"},
	}
	for _, tc := range badCases {
		if _, err := importsettings.ParseAssetSource([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got err=%v, want containing %q", tc.name, err, tc.want)
		}
	}
}

func TestAssetSourceLineageRoundTripAndValidation(t *testing.T) {
	const digest = "0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0"
	const golden = importsettings.AssetSourceSchemaComment + `
version: 1
kind: images
generator: pixel-gen
prompt: ice slime
references:
  - art/characters/slime.png
  - brief.yaml#art
commercialUse: true
sha256: ` + digest + `
parameters:
  count: "4"
  kind: images
  vary_seed: "81515"
derivedFrom:
  asset: art/characters/slime_frost.png
  sha256: ` + digest + `
referenceHashes:
  art/characters/slime.png: ` + digest + `
`
	src, err := importsettings.ParseAssetSource([]byte(golden))
	if err != nil {
		t.Fatalf("ParseAssetSource: %v", err)
	}
	if src.SHA256 != digest || src.Parameters["vary_seed"] != "81515" || src.DerivedFrom == nil || src.DerivedFrom.Asset != "art/characters/slime_frost.png" || src.ReferenceHashes["art/characters/slime.png"] != digest {
		t.Fatalf("parsed lineage = %+v", src)
	}
	again, err := importsettings.EncodeAssetSource(src)
	if err != nil {
		t.Fatalf("EncodeAssetSource: %v", err)
	}
	if string(again) != golden {
		t.Fatalf("round trip changed the sidecar:\ngot:\n%s\nwant:\n%s", again, golden)
	}
	src.DerivedFrom.SHA256 = ""
	if _, err := importsettings.EncodeAssetSource(src); err != nil {
		t.Fatalf("derivedFrom without sha256 refused: %v", err)
	}

	base := "version: 1\ngenerator: pixel-gen\nprompt: slime\nreferences: [art/a.png]\n"
	badCases := []struct {
		name string
		yaml string
		want string
	}{
		{"short sha256", base + "sha256: abc\n", "sha256"},
		{"upper-case sha256", base + "sha256: " + strings.ToUpper(digest) + "\n", "sha256"},
		{"derivedFrom without asset", base + "derivedFrom:\n  sha256: " + digest + "\n", "derivedFrom.asset"},
		{"derivedFrom unknown field", base + "derivedFrom:\n  asset: a.png\n  id: 3\n", "id"},
		{"bad derivedFrom sha256", base + "derivedFrom:\n  asset: a.png\n  sha256: xyz\n", "derivedFrom.sha256"},
		{"hash for unlisted reference", base + "referenceHashes:\n  art/b.png: " + digest + "\n", "art/b.png"},
		{"bad reference hash", base + "referenceHashes:\n  art/a.png: nope\n", "referenceHashes.art/a.png"},
		{"empty reference hash", base + "referenceHashes:\n  art/a.png: \"\"\n", "referenceHashes.art/a.png"},
		{"multi-line parameter", base + "parameters:\n  refine: \"a\\nb\"\n", "parameters.refine"},
	}
	for _, tc := range badCases {
		if _, err := importsettings.ParseAssetSource([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got err=%v, want containing %q", tc.name, err, tc.want)
		}
	}
}

func TestAssetSourceRejectsDuplicateCoveredFiles(t *testing.T) {
	src := &importsettings.AssetSource{
		Version:   importsettings.AssetSourceVersion,
		Generator: "pixel-gen",
		Prompt:    "two files",
		Files:     []string{"art/a.png", "art/a.png"},
	}
	if _, err := importsettings.EncodeAssetSource(src); err == nil || !strings.Contains(err.Error(), "duplicate covered file") {
		t.Fatalf("EncodeAssetSource duplicate files error = %v", err)
	}
}

func TestAssetSourceV2ValidationAndMigration(t *testing.T) {
	seed := int64(42)
	v1 := &importsettings.AssetSource{
		Version:       importsettings.AssetSourceVersion,
		Kind:          "textures",
		Files:         []string{`art\stone.png`, "art/stone.material.yaml"},
		Generator:     "tex-gen",
		Model:         "pbr-v1",
		Prompt:        "stone tiles",
		Seed:          &seed,
		License:       "CC0-1.0",
		CommercialUse: true,
		ApprovedBy:    "kim",
	}
	v2, err := importsettings.MigrateAssetSource(v1)
	if err != nil {
		t.Fatalf("MigrateAssetSource: %v", err)
	}
	if v2.Version != importsettings.AssetSourceCurrentVersion {
		t.Fatalf("migrated version = %d, want %d", v2.Version, importsettings.AssetSourceCurrentVersion)
	}
	if len(v2.Files) != 2 || v2.Files[0] != "art/stone.png" || v2.Files[1] != "art/stone.material.yaml" {
		t.Fatalf("migrated files = %v, want cleaned slash paths", v2.Files)
	}
	encoded, err := importsettings.EncodeAssetSource(v2)
	if err != nil {
		t.Fatalf("EncodeAssetSource(v2): %v", err)
	}
	if !strings.HasPrefix(string(encoded), importsettings.AssetSourceSchemaCommentV2+"\n") {
		t.Fatalf("encoded v2 header = %q, want %q", string(encoded), importsettings.AssetSourceSchemaCommentV2)
	}
	parsed, err := importsettings.ParseAssetSource(encoded)
	if err != nil {
		t.Fatalf("ParseAssetSource(v2): %v", err)
	}
	again, err := importsettings.EncodeAssetSource(parsed)
	if err != nil || string(again) != string(encoded) {
		t.Fatalf("v2 round-trip mismatch:\ngot:\n%s\nwant:\n%s", again, encoded)
	}

	for _, tc := range []struct {
		name string
		yaml string
		want string
	}{
		{"invalid v2 kind", "version: 2\nkind: meshes\ngenerator: g\nprompt: p\n", "invalid kind"},
		{"parent traversal file", "version: 2\nkind: models\nfiles:\n  - ../escape.glb\ngenerator: g\nprompt: p\n", "invalid covered file path"},
		{"absolute file", "version: 2\nkind: models\nfiles:\n  - /abs/file.glb\ngenerator: g\nprompt: p\n", "invalid covered file path"},
		{"unsupported v3", "version: 3\ngenerator: g\nprompt: p\n", "unsupported asset source version"},
	} {
		if _, err := importsettings.ParseAssetSource([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want containing %q", tc.name, err, tc.want)
		}
	}
}
