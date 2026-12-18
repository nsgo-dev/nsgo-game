package refs_test

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	gameproject "github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestScanMoveAndIndexLocalizedAssetManifest(t *testing.T) {
	gameYAML := `version: 2
name: Voice Game
id: dev.example.voicegame
appVersion: 0.1.0
window:
  width: 640
  height: 360
l10n:
  assetManifests:
    - l10n/assets.yaml
`
	manifestYAML := `# Voice lines and localized art
version: 1
base_locale: en
assets:
  voice/intro.wav:
    en: locales/en/voice/intro.wav
    ja: locales/ja/voice/intro.wav # Japanese dub
groups:
  voice:
    - voice/intro.wav
`
	fsys := fstest.MapFS{
		"game.yaml":                  {Data: []byte(gameYAML)},
		"l10n/assets.yaml":           {Data: []byte(manifestYAML)},
		"locales/en/voice/intro.wav": {Data: []byte("en-audio")},
		"locales/ja/voice/intro.wav": {Data: []byte("ja-audio")},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if len(proj.Problems) != 0 {
		t.Fatalf("unexpected Problems: %+v", proj.Problems)
	}

	var manifestFile *refs.File
	for _, f := range proj.Files {
		if f.Path == "l10n/assets.yaml" {
			manifestFile = f
		}
	}
	if manifestFile == nil || manifestFile.Kind != refs.KindAssetManifest {
		t.Fatalf("l10n/assets.yaml file = %+v, want KindAssetManifest", manifestFile)
	}

	// Verify both game.yaml -> manifest and manifest -> variant refs were scanned.
	var variantTargets []string
	var manifestRefFound bool
	for _, r := range proj.Refs {
		if r.File == "game.yaml" && r.Field == gameproject.FieldL10nAssetManifest && r.Target == "l10n/assets.yaml" {
			manifestRefFound = true
		}
		if r.File == "l10n/assets.yaml" && r.Field == refs.FieldAssetVariant {
			variantTargets = append(variantTargets, r.Target)
		}
	}
	if !manifestRefFound {
		t.Fatalf("missing game.yaml FieldL10nAssetManifest ref in %+v", proj.Refs)
	}
	if want := []string{"locales/en/voice/intro.wav", "locales/ja/voice/intro.wav"}; !slices.Equal(variantTargets, want) {
		t.Fatalf("variantTargets = %v, want %v", variantTargets, want)
	}

	// PlanIndex lists the manifest and both variant files in game.index.yaml.
	idxPlan, err := refs.PlanIndex(fsys, refs.IndexOptions{})
	if err != nil {
		t.Fatalf("PlanIndex: %v", err)
	}
	var idxData []byte
	for _, w := range idxPlan.Writes {
		if w.Path == refs.IndexFileName {
			idxData = w.Data
		}
	}
	if len(idxData) == 0 {
		t.Fatalf("PlanIndex did not write %s: %+v", refs.IndexFileName, idxPlan.Writes)
	}
	ix, err := refs.ParseIndex(idxData)
	if err != nil {
		t.Fatalf("ParseIndex: %v", err)
	}
	for _, wantPath := range []string{"l10n/assets.yaml", "locales/en/voice/intro.wav", "locales/ja/voice/intro.wav"} {
		if _, ok := ix.Lookup(wantPath); !ok {
			t.Errorf("index missing %q; files = %+v", wantPath, ix.Files)
		}
	}

	// PlanMove of a variant file rewrites l10n/assets.yaml in place while preserving comments and key order.
	mvPlan, err := refs.PlanMove(fsys, "locales/ja/voice/intro.wav", "locales/ja/voice/opening.wav")
	if err != nil {
		t.Fatalf("PlanMove variant: %v", err)
	}
	var rewrittenManifest string
	for _, w := range mvPlan.Writes {
		if w.Path == "l10n/assets.yaml" {
			rewrittenManifest = string(w.Data)
		}
	}
	if rewrittenManifest == "" {
		t.Fatalf("PlanMove did not rewrite l10n/assets.yaml; writes=%+v", mvPlan.Writes)
	}
	wantManifest := strings.Replace(manifestYAML, "locales/ja/voice/intro.wav", "locales/ja/voice/opening.wav", 1)
	if rewrittenManifest != wantManifest {
		t.Fatalf("rewritten manifest mismatch:\n--- got ---\n%s\n--- want ---\n%s", rewrittenManifest, wantManifest)
	}
	if _, err := l10n.ParseAssetManifest([]byte(rewrittenManifest)); err != nil {
		t.Fatalf("rewritten manifest failed ParseAssetManifest: %v", err)
	}

	// PlanMove of the manifest file itself rewrites game.yaml's l10n.assetManifests entry.
	mvManifestPlan, err := refs.PlanMove(fsys, "l10n/assets.yaml", "assets/localized.yaml")
	if err != nil {
		t.Fatalf("PlanMove manifest: %v", err)
	}
	var rewrittenGame string
	for _, w := range mvManifestPlan.Writes {
		if w.Path == "game.yaml" {
			rewrittenGame = string(w.Data)
		}
	}
	wantGame := strings.Replace(gameYAML, "l10n/assets.yaml", "assets/localized.yaml", 1)
	if rewrittenGame != wantGame {
		t.Fatalf("rewritten game.yaml mismatch:\n--- got ---\n%s\n--- want ---\n%s", rewrittenGame, wantGame)
	}

	// PlanIndex recovers a variant file moved outside game mv via SHA-256 and rewrites the manifest.
	movedFS := fstest.MapFS{
		"game.yaml":                  {Data: []byte(gameYAML)},
		"l10n/assets.yaml":           {Data: []byte(manifestYAML)},
		refs.IndexFileName:           {Data: idxData},
		"locales/en/voice/intro.wav": {Data: []byte("en-audio")},
		"locales/ja/voice/moved.wav": {Data: []byte("ja-audio")},
	}
	recoverPlan, err := refs.PlanIndex(movedFS, refs.IndexOptions{})
	if err != nil {
		t.Fatalf("PlanIndex recover: %v", err)
	}
	var recoveredManifest string
	for _, w := range recoverPlan.Writes {
		if w.Path == "l10n/assets.yaml" {
			recoveredManifest = string(w.Data)
		}
	}
	if !strings.Contains(recoveredManifest, "ja: locales/ja/voice/moved.wav # Japanese dub") {
		t.Fatalf("PlanIndex did not recover moved variant in manifest:\n%s", recoveredManifest)
	}
}
