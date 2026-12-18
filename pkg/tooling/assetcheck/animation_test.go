package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckAnimationSoundsNestedClipsAndCycles(t *testing.T) {
	t.Run("valid sounds and nested clip", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml": &fstest.MapFile{Data: []byte("version: 1\nid: dev.example.demo\nname: Demo\nappVersion: 0.1.0\nwindow: {width: 800, height: 600}\n")},
			"anims/hit.animation.yaml": &fstest.MapFile{Data: []byte(`type: animation
version: 1
length: 0.5
sounds:
  - {time: 0.1, sound: sounds/sword.sound.yaml}
clips:
  - {time: 0.2, target: weapon, clip: anims/glow.animation.yaml}
`)},
			"anims/glow.animation.yaml": &fstest.MapFile{Data: []byte("type: animation\nversion: 1\nlength: 0.2\n")},
			"sounds/sword.sound.yaml":   &fstest.MapFile{Data: []byte("type: sound\nversion: 1\nvariants:\n  - {source: sfx/sword.wav}\n")},
			"sfx/sword.wav":             &fstest.MapFile{Data: []byte("RIFF")},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 0 {
			t.Fatalf("unexpected problems: %+v", rep.Problems)
		}
	})

	t.Run("nested clip cycle refused", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml": &fstest.MapFile{Data: []byte("version: 1\nid: dev.example.demo\nname: Demo\nappVersion: 0.1.0\nwindow: {width: 800, height: 600}\n")},
			"anims/a.animation.yaml": &fstest.MapFile{Data: []byte(`type: animation
version: 1
length: 0.5
clips:
  - {time: 0.1, clip: anims/b.animation.yaml}
`)},
			"anims/b.animation.yaml": &fstest.MapFile{Data: []byte(`type: animation
version: 1
length: 0.5
clips:
  - {time: 0.1, clip: anims/a.animation.yaml}
`)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		found := false
		for _, p := range rep.Problems {
			if strings.Contains(p.Message, "nested clip cycle") {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected nested clip cycle problem, got %+v", rep.Problems)
		}
	})

	t.Run("nested clip DAG exceeding max depth refused", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml": &fstest.MapFile{Data: []byte("version: 1\nid: dev.example.demo\nname: Demo\nappVersion: 0.1.0\nwindow: {width: 800, height: 600}\n")},
		}
		// Shared tail of height 4: t0 -> t1 -> t2 -> t3 -> t4.
		for i := range 5 {
			body := "type: animation\nversion: 1\nlength: 0.5\n"
			if i < 4 {
				body += "clips:\n  - {time: 0, clip: anims/t" + string(rune('0'+i+1)) + ".animation.yaml}\n"
			}
			fsys["anims/t"+string(rune('0'+i))+".animation.yaml"] = &fstest.MapFile{Data: []byte(body)}
		}
		// Deep branch b0..b13 -> t0 (total depth 19 > 16).
		for i := range 14 {
			next := "anims/t0.animation.yaml"
			if i+1 < 14 {
				next = "anims/b" + string(rune('a'+i+1)) + ".animation.yaml"
			}
			fsys["anims/b"+string(rune('a'+i))+".animation.yaml"] = &fstest.MapFile{
				Data: []byte("type: animation\nversion: 1\nlength: 0.5\nclips:\n  - {time: 0, clip: " + next + "}\n"),
			}
		}
		// Root references shallow t0 first, then deep branch ba.
		fsys["anims/a_root.animation.yaml"] = &fstest.MapFile{
			Data: []byte("type: animation\nversion: 1\nlength: 0.5\nclips:\n  - {time: 0, clip: anims/t0.animation.yaml}\n  - {time: 0.1, clip: anims/ba.animation.yaml}\n"),
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		found := false
		for _, p := range rep.Problems {
			if strings.Contains(p.Message, "nested clip depth exceeds maximum") {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected nested clip depth problem, got %+v", rep.Problems)
		}
	})
}
