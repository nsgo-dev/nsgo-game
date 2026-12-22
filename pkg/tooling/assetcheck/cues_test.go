package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckCueFilesTagsAndAssets(t *testing.T) {
	const validTags = `version: 1
tags:
  - name: cue.hit.fire
  - name: cue.status.burning
  - name: status.debuff.burn
`
	const validParticles = `version: 1
rate: 20
maxParticles: 32
lifetimeMin: 100ms
lifetimeMax: 200ms
`
	const validSound = `type: sound
version: 1
variants:
  - source: audio/fire.wav
`

	t.Run("valid cues, abilities and stats pass", func(t *testing.T) {
		fsys := fstest.MapFS{
			"tags.yaml":                 {Data: []byte(validTags)},
			"fx/burning.particles.yaml": {Data: []byte(validParticles)},
			"sfx/burning.sound.yaml":    {Data: []byte(validSound)},
			"audio/fire.wav":            {Data: []byte("RIFF")},
			"data/cues.yaml": {Data: []byte(`version: 1
cues:
  - tag: cue.hit.fire
    once: true
    shake:
      amplitude: 2
      duration: 100ms
  - tag: cue.status.burning
    whileActive: true
    particles:
      file: fx/burning.particles.yaml
      attach: chest
    sound:
      file: sfx/burning.sound.yaml
      loop: true
`)},
			"data/abilities.yaml": {Data: []byte(`version: 2
abilities:
  - id: fireball
    cues: [cue.hit.fire]
`)},
			"data/stats.yaml": {Data: []byte(`version: 2
stats:
  - name: health
    base: 100
effects:
  - name: burn
    kind: timed
    steps: 6
    cue: cue.status.burning
    grantTags: [status.debuff.burn]
`)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if !rep.OK() {
			t.Fatalf("unexpected problems: %+v", rep.Problems)
		}
		if rep.Cues != 1 {
			t.Fatalf("rep.Cues = %d, want 1", rep.Cues)
		}
	})

	t.Run("missing particle and sound assets report file and line", func(t *testing.T) {
		fsys := fstest.MapFS{
			"data/cues.yaml": {Data: []byte(`version: 1
cues:
  - tag: cue.status.burning
    whileActive: true
    particles:
      file: fx/missing.particles.yaml
    sound:
      file: sfx/missing.sound.yaml
`)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 2 {
			t.Fatalf("Problems = %+v, want 2", rep.Problems)
		}
		if rep.Problems[0].File != "data/cues.yaml" || rep.Problems[0].Line != 6 || !strings.Contains(rep.Problems[0].Message, "fx/missing.particles.yaml") {
			t.Errorf("problem[0] = %+v", rep.Problems[0])
		}
		if rep.Problems[1].File != "data/cues.yaml" || rep.Problems[1].Line != 8 || !strings.Contains(rep.Problems[1].Message, "sfx/missing.sound.yaml") {
			t.Errorf("problem[1] = %+v", rep.Problems[1])
		}
	})

	t.Run("invalid particle YAML and sound YAML are reported", func(t *testing.T) {
		fsys := fstest.MapFS{
			"fx/bad.particles.yaml": {Data: []byte("version: 99\n")},
			"sfx/bad.sound.yaml":    {Data: []byte("type: sound\nversion: 1\nvariants: []\n")},
			"combat.cues.yaml": {Data: []byte(`version: 1
cues:
  - tag: cue.status.burning
    whileActive: true
    particles:
      file: fx/bad.particles.yaml
    sound:
      file: sfx/bad.sound.yaml
`)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 2 {
			t.Fatalf("Problems = %+v, want 2", rep.Problems)
		}
		if rep.Problems[0].File != "fx/bad.particles.yaml" || rep.Problems[1].File != "sfx/bad.sound.yaml" {
			t.Fatalf("unexpected problem files: %+v", rep.Problems)
		}
	})

	t.Run("3D emitters, unsuffixed 3D emitters and effects with emitters3d are checked as 3D", func(t *testing.T) {
		const sparks3D = `version: 1
shape:
  kind: sphere
  radius: 0.5
rate: 20
`
		fsys := fstest.MapFS{
			"fx/sparks.particles3d.yaml": {Data: []byte(sparks3D)},
			"fx/sparks3d.yaml":           {Data: []byte(sparks3D)},
			"fx/sparks.effect.yaml":      {Data: []byte("version: 1\nemitters3d:\n  - file: fx/sparks.particles3d.yaml\n    offsetZ: 1\n")},
			"fx/broken.effect.yaml":      {Data: []byte("version: 1\nemitters3d:\n  - file: fx/broken.particles3d.yaml\n")},
			"fx/broken.particles3d.yaml": {Data: []byte("version: 1\nshape:\n  kind: teapot\n")},
			"data/cues.yaml": {Data: []byte(`version: 1
cues:
  - tag: cue.hit.sparks
    once: true
    particles:
      file: fx/sparks.particles3d.yaml
      duration: 300ms
  - tag: cue.hit.effect
    once: true
    particles:
      file: fx/sparks.effect.yaml
  - tag: cue.hit.unsuffixed
    once: true
    particles:
      file: fx/sparks3d.yaml
  - tag: cue.hit.broken
    once: true
    particles:
      file: fx/broken.effect.yaml
`)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		var cueProblems []assetcheck.Problem
		for _, p := range rep.Problems {
			if p.File != "fx/broken.particles3d.yaml" {
				t.Errorf("unexpected problem %+v", p)
				continue
			}
			cueProblems = append(cueProblems, p)
		}
		if len(cueProblems) == 0 {
			t.Fatalf("Problems = %+v, want the broken 3D emitter reported", rep.Problems)
		}
	})

	t.Run("undeclared cue tags in cues.yaml, abilities.yaml and stats.yaml report suggestions", func(t *testing.T) {
		fsys := fstest.MapFS{
			"tags.yaml": {Data: []byte(validTags)},
			"data/cues.yaml": {Data: []byte(`version: 1
cues:
  - tag: cue.hit.firee
    once: true
    animation: hit
`)},
			"data/abilities.yaml": {Data: []byte(`version: 2
abilities:
  - id: fireball
    cues: [cue.hit.firee]
`)},
			"data/stats.yaml": {Data: []byte(`version: 2
stats:
  - name: health
    base: 100
effects:
  - name: burn
    kind: timed
    steps: 4
    cue: cue.status.burningg
`)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 3 {
			t.Fatalf("Problems = %+v, want 3", rep.Problems)
		}
		wantHints := map[string]string{
			"data/abilities.yaml": "cue.hit.fire",
			"data/cues.yaml":      "cue.hit.fire",
			"data/stats.yaml":     "cue.status.burning",
		}
		for _, p := range rep.Problems {
			want, ok := wantHints[p.File]
			if !ok {
				t.Errorf("unexpected problem file %+v", p)
				continue
			}
			if !strings.Contains(p.Message, want) {
				t.Errorf("problem %+v missing suggestion %q", p, want)
			}
		}
	})

	t.Run("path traversal in cue particle and sound paths is refused", func(t *testing.T) {
		fsys := fstest.MapFS{
			"data/cues.yaml": {Data: []byte(`version: 1
cues:
  - tag: cue.hit.escape
    once: true
    particles:
      file: ../../etc/passwd
    sound:
      file: /etc/passwd
`)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 2 {
			t.Fatalf("Problems = %+v, want 2", rep.Problems)
		}
	})
}
