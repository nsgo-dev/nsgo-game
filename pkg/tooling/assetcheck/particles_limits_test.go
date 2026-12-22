package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestCheckParticleLoadLimitsReportsFileAndLine(t *testing.T) {
	t.Run("2d_scene_referenced_over_limit", func(t *testing.T) {
		fsys := fstest.MapFS{
			"fx/over.particles.yaml": {Data: []byte("version: 1\nspace: world\nmaxParticles: 4000000000\n")},
			"scenes/level.scene.yaml": {Data: []byte(`version: 2
layers:
  - name: fx
    objects:
      - id: torch
        particles:
          file: fx/over.particles.yaml
`)},
		}
		rep := mustCheck(t, fsys)
		if len(rep.Problems) != 1 {
			t.Fatalf("got %d problems, want 1:\n%s", len(rep.Problems), problems(rep))
		}
		p := rep.Problems[0]
		if p.File != "fx/over.particles.yaml" || p.Line != 3 || !strings.Contains(p.Message, "maxParticles") {
			t.Fatalf("problem = %+v, want fx/over.particles.yaml:3 naming maxParticles", p)
		}
	})

	t.Run("2d_standalone_negative", func(t *testing.T) {
		fsys := fstest.MapFS{
			"fx/neg.particles.yaml": {Data: []byte("version: 1\nspace: world\nrate: -10\n")},
		}
		rep := mustCheck(t, fsys)
		if len(rep.Problems) != 1 {
			t.Fatalf("got %d problems, want 1:\n%s", len(rep.Problems), problems(rep))
		}
		p := rep.Problems[0]
		if p.File != "fx/neg.particles.yaml" || p.Line != 3 || !strings.Contains(p.Message, "rate") {
			t.Fatalf("problem = %+v, want fx/neg.particles.yaml:3 naming rate", p)
		}
	})

	t.Run("3d_standalone_over_limit_and_negative", func(t *testing.T) {
		fsys := fstest.MapFS{
			"fx/over3d.particles3d.yaml": {Data: []byte("version: 1\nrate: 10\nmaxParticles: 4000000000\n")},
			"fx/neg3d.particles3d.yaml":  {Data: []byte("version: 1\nrate: 10\nlifetimeMin: -2s\n")},
		}
		rep := mustCheck(t, fsys)
		if len(rep.Problems) != 2 {
			t.Fatalf("got %d problems, want 2:\n%s", len(rep.Problems), problems(rep))
		}
		var sawOver, sawNeg bool
		for _, p := range rep.Problems {
			if p.File == "fx/over3d.particles3d.yaml" && p.Line == 3 && strings.Contains(p.Message, "maxParticles") {
				sawOver = true
			}
			if p.File == "fx/neg3d.particles3d.yaml" && p.Line == 3 && strings.Contains(p.Message, "lifetimeMin") {
				sawNeg = true
			}
		}
		if !sawOver || !sawNeg {
			t.Fatalf("problems did not report exact offending lines:\n%s", problems(rep))
		}
	})

	t.Run("3d_scene_referenced_includes_offending_line", func(t *testing.T) {
		fsys := fstest.MapFS{
			"fx/over3d.particles3d.yaml": {Data: []byte("version: 1\nrate: 10\nmaxParticles: 4000000000\n")},
			"scenes/fx.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: sparks
        particles3d:
          file: fx/over3d.particles3d.yaml
`)},
		}
		rep := mustCheck(t, fsys)
		if len(rep.Problems) != 1 {
			t.Fatalf("got %d problems, want 1:\n%s", len(rep.Problems), problems(rep))
		}
		p := rep.Problems[0]
		if p.File != "scenes/fx.scene.yaml" || p.Line != 7 || !strings.Contains(p.Message, "fx/over3d.particles3d.yaml:3:") || !strings.Contains(p.Message, "maxParticles") {
			t.Fatalf("problem = %+v, want scenes/fx.scene.yaml:7 referencing fx/over3d.particles3d.yaml:3 maxParticles", p)
		}
	})
}
