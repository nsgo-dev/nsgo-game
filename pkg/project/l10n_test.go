package project_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

func TestL10nSectionRoundTripCloneAndPathRefs(t *testing.T) {
	src := `version: 2
name: Voice Game
id: dev.example.voicegame
appVersion: 0.1.0
window:
  width: 640
  height: 360
l10n:
  assetManifests:
    - assets.yaml
    - l10n/voice.yml
`
	f, err := project.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if f.L10n == nil || len(f.L10n.AssetManifests) != 2 || f.L10n.AssetManifests[0] != "assets.yaml" || f.L10n.AssetManifests[1] != "l10n/voice.yml" {
		t.Fatalf("L10n = %+v, want [assets.yaml l10n/voice.yml]", f.L10n)
	}

	cl := f.Clone()
	cl.L10n.AssetManifests[0] = "other.yaml"
	if f.L10n.AssetManifests[0] != "assets.yaml" {
		t.Fatal("Clone shared L10n.AssetManifests slice")
	}

	out, err := project.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(out) != src {
		t.Fatalf("Encode mismatch:\n--- got ---\n%s\n--- want ---\n%s", out, src)
	}

	refs, err := project.PathRefs([]byte(src))
	if err != nil {
		t.Fatalf("PathRefs: %v", err)
	}
	if len(refs) != 2 {
		t.Fatalf("PathRefs len = %d, want 2: %+v", len(refs), refs)
	}
	for i, want := range []string{"assets.yaml", "l10n/voice.yml"} {
		if refs[i].Field != project.FieldL10nAssetManifest || refs[i].Node.Value != want || refs[i].Dir || refs[i].Output {
			t.Errorf("refs[%d] = %+v, want FieldL10nAssetManifest %q", i, refs[i], want)
		}
	}

	var visited []string
	f.EachPath(func(field string, p *string) {
		if field == project.FieldL10nAssetManifest {
			visited = append(visited, *p)
		}
	})
	if len(visited) != 2 || visited[0] != "assets.yaml" || visited[1] != "l10n/voice.yml" {
		t.Fatalf("EachPath visited = %v", visited)
	}

	// Reject invalid paths, non-YAML paths, and duplicates.
	badCases := []string{
		"l10n:\n  assetManifests:\n    - ../assets.yaml\n",
		"l10n:\n  assetManifests:\n    - assets.json\n",
		"l10n:\n  assetManifests:\n    - .\n",
		"l10n:\n  assetManifests:\n    - \"\"\n",
		"l10n:\n  assetManifests:\n    - assets.yaml\n    - assets.yaml\n",
		"l10n:\n  unknownField: true\n",
	}
	const head = "version: 2\nname: Voice Game\nid: dev.example.voicegame\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n"
	for _, tc := range badCases {
		if _, err := project.Parse([]byte(head + tc)); err == nil {
			t.Errorf("expected error for:\n%s", tc)
		}
	}
}
