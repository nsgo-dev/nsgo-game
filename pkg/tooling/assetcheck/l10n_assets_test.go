package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

const l10nTestGameYAML = `version: 2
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

const l10nTestEnTable = `version: 1
locale: en
strings:
  menu.play: Play
`

const l10nTestJaTable = `version: 1
locale: ja
strings:
  menu.play: プレイ
`

const l10nTestZhTable = `version: 1
locale: zh-Hans
strings:
  menu.play: 开始游戏
`

func TestCheckL10nAssetManifestValidComplete(t *testing.T) {
	fsys := fstest.MapFS{
		"game.yaml":                  {Data: []byte(l10nTestGameYAML)},
		"strings/en.yaml":            {Data: []byte(l10nTestEnTable)},
		"strings/ja.yaml":            {Data: []byte(l10nTestJaTable)},
		"locales/en/voice/intro.wav": {Data: []byte("en")},
		"locales/ja/voice/intro.wav": {Data: []byte("ja")},
		"l10n/assets.yaml": {Data: []byte(`version: 1
base_locale: en
assets:
  voice/intro.wav:
    en: locales/en/voice/intro.wav
    ja: locales/ja/voice/intro.wav
groups:
  voice:
    - voice/intro.wav
`)},
	}

	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !rep.OK() {
		t.Fatalf("unexpected Problems: %+v", rep.Problems)
	}
	if len(rep.Warnings) != 0 {
		t.Fatalf("unexpected Warnings: %+v", rep.Warnings)
	}
	if rep.AssetManifests != 1 {
		t.Fatalf("AssetManifests = %d, want 1", rep.AssetManifests)
	}
	if !strings.Contains(rep.Summary(), "1 asset manifest") {
		t.Fatalf("Summary = %q, want mention of 1 asset manifest", rep.Summary())
	}
}

func TestCheckL10nAssetManifestMissingVariantFileIsError(t *testing.T) {
	fsys := fstest.MapFS{
		"game.yaml":                  {Data: []byte(l10nTestGameYAML)},
		"strings/en.yaml":            {Data: []byte(l10nTestEnTable)},
		"strings/ja.yaml":            {Data: []byte(l10nTestJaTable)},
		"locales/en/voice/intro.wav": {Data: []byte("en")},
		"l10n/assets.yaml": {Data: []byte(`version: 1
base_locale: en
assets:
  voice/intro.wav:
    en: locales/en/voice/intro.wav
    ja: locales/ja/voice/missing.wav
`)},
	}

	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if rep.OK() || len(rep.Problems) != 1 {
		t.Fatalf("Problems = %+v, want 1 error for missing variant file", rep.Problems)
	}
	p := rep.Problems[0]
	if p.File != "l10n/assets.yaml" || p.Line != 6 || !strings.Contains(p.Message, "locales/ja/voice/missing.wav") || !strings.Contains(p.Message, "not found") {
		t.Fatalf("Problem = %+v, want l10n/assets.yaml:6 missing variant error", p)
	}
}

func TestCheckL10nAssetManifestCoverageReportWarnings(t *testing.T) {
	fsys := fstest.MapFS{
		"game.yaml":                  {Data: []byte(l10nTestGameYAML)},
		"strings/en.yaml":            {Data: []byte(l10nTestEnTable)},
		"strings/ja.yaml":            {Data: []byte(l10nTestJaTable)},
		"strings/zh-Hans.yaml":       {Data: []byte(l10nTestZhTable)},
		"locales/en/voice/intro.wav": {Data: []byte("en-intro")},
		"locales/en/voice/outro.wav": {Data: []byte("en-outro")},
		"locales/ja/voice/intro.wav": {Data: []byte("ja-intro")},
		"l10n/assets.yaml": {Data: []byte(`version: 1
base_locale: en
assets:
  voice/intro.wav:
    en: locales/en/voice/intro.wav
    ja: locales/ja/voice/intro.wav
  voice/outro.wav:
    en: locales/en/voice/outro.wav
`)},
	}

	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	// Missing per-locale variants are warnings, not fatal errors (fallback still works).
	if !rep.OK() {
		t.Fatalf("expected OK() with coverage warnings only, got Problems: %+v", rep.Problems)
	}
	if len(rep.Warnings) != 2 {
		t.Fatalf("Warnings = %+v, want 2 (ja and zh-Hans)", rep.Warnings)
	}
	if w := rep.Warnings[0]; w.File != "l10n/assets.yaml" || w.Line != 3 || !strings.Contains(w.Message, `locale "ja"`) || !strings.Contains(w.Message, "50% coverage") || !strings.Contains(w.Message, "voice/outro.wav") {
		t.Errorf("Warnings[0] = %+v, want ja 50%% coverage missing voice/outro.wav", w)
	}
	if w := rep.Warnings[1]; w.File != "l10n/assets.yaml" || w.Line != 3 || !strings.Contains(w.Message, `locale "zh-Hans"`) || !strings.Contains(w.Message, "0% coverage") || !strings.Contains(w.Message, "voice/intro.wav, voice/outro.wav") {
		t.Errorf("Warnings[1] = %+v, want zh-Hans 0%% coverage missing both voice lines", w)
	}
	if !strings.Contains(rep.Summary(), "2 warnings") {
		t.Errorf("Summary = %q, want 2 warnings", rep.Summary())
	}
}

func TestCheckL10nAssetManifestInvalidYAMLReportsError(t *testing.T) {
	fsys := fstest.MapFS{
		"game.yaml": {Data: []byte(l10nTestGameYAML)},
		"l10n/assets.yaml": {Data: []byte(`version: 1
base_locale: zh_hans
assets:
  voice/intro.wav:
    en: locales/en/voice/intro.wav
`)},
		"locales/en/voice/intro.wav": {Data: []byte("en")},
	}

	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if rep.OK() || len(rep.Problems) != 1 {
		t.Fatalf("Problems = %+v, want 1 schema validation error", rep.Problems)
	}
	if p := rep.Problems[0]; p.File != "l10n/assets.yaml" || p.Line != 2 || !strings.Contains(p.Message, "zh-Hans") {
		t.Fatalf("Problem = %+v, want l10n/assets.yaml:2 canonical locale error", p)
	}
}
