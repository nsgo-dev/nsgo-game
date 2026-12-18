package refs_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestScanAndPlanMoveFollowsAnimationSoundsAndNestedClips(t *testing.T) {
	fsys := fstest.MapFS{
		"game.yaml": &fstest.MapFile{Data: []byte("version: 1\nid: dev.example.demo\nname: Demo\nappVersion: 0.1.0\nwindow: {width: 800, height: 600}\n")},
		"anims/hit.animation.yaml": &fstest.MapFile{Data: []byte(`type: animation
version: 1
length: 0.5
sounds:
  - {time: 0.1, sound: sounds/sword.sound.yaml}
clips:
  - {time: 0.2, target: weapon, clip: anims/weapon_glow.animation.yaml}
`)},
		"anims/weapon_glow.animation.yaml": &fstest.MapFile{Data: []byte("type: animation\nversion: 1\nlength: 0.2\n")},
		"sounds/sword.sound.yaml":          &fstest.MapFile{Data: []byte("type: sound\nversion: 1\nvariants:\n  - {source: sfx/sword.wav}\n")},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	var gotSound, gotClip bool
	for _, r := range proj.Refs {
		if r.File == "anims/hit.animation.yaml" && r.Field == refs.FieldSound && r.Target == "sounds/sword.sound.yaml" {
			gotSound = true
		}
		if r.File == "anims/hit.animation.yaml" && r.Field == refs.FieldClip && r.Target == "anims/weapon_glow.animation.yaml" {
			gotClip = true
		}
	}
	if !gotSound || !gotClip {
		t.Fatalf("missing animation refs (sound=%v clip=%v) in %+v", gotSound, gotClip, proj.Refs)
	}

	plan, err := refs.PlanMove(fsys, "sounds/sword.sound.yaml", "audio/sfx/sword.sound.yaml")
	if err != nil {
		t.Fatalf("PlanMove sound: %v", err)
	}
	rewrote := false
	for _, w := range plan.Writes {
		if w.Path == "anims/hit.animation.yaml" && strings.Contains(string(w.Data), "audio/sfx/sword.sound.yaml") {
			rewrote = true
		}
	}
	if !rewrote {
		t.Fatalf("PlanMove did not rewrite sound ref in anims/hit.animation.yaml: %+v", plan.Writes)
	}
}
