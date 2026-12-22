package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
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

	t.Run("cutscene_2d_and_3d_deduplicated", func(t *testing.T) {
		fsys := fstest.MapFS{
			"scenes/world.scene.yaml":    {Data: []byte("version: 4\nname: world\nlayers:\n  - name: main\n    objects:\n      - id: actor\n        posZ: 1\n")},
			"fx/over2d.particles.yaml":   {Data: []byte("version: 1\nmaxParticles: 4000000000\n")},
			"fx/over3d.particles3d.yaml": {Data: []byte("version: 1\nmaxParticles: 4000000000\n")},
			"cutscenes/intro.cutscene.yaml": {Data: []byte(`version: 2
scene: scenes/world.scene.yaml
length: 2s
tracks:
  - id: fx
    kind: control
    clips:
      - {id: c2d, start: 0s, duration: 1s, particles: fx/over2d.particles.yaml}
      - {id: c3d, start: 1s, duration: 1s, particles3d: fx/over3d.particles3d.yaml}
`)},
		}
		rep := mustCheck(t, fsys)
		if len(rep.Problems) != 2 {
			t.Fatalf("got %d problems, want 2 (no duplicate standalone reports):\n%s", len(rep.Problems), problems(rep))
		}
		var saw2D, saw3D bool
		for _, p := range rep.Problems {
			if p.File == "cutscenes/intro.cutscene.yaml" && strings.Contains(p.Message, "fx/over2d.particles.yaml:2:") && strings.Contains(p.Message, "maxParticles") {
				saw2D = true
			}
			if p.File == "cutscenes/intro.cutscene.yaml" && strings.Contains(p.Message, "fx/over3d.particles3d.yaml:2:") && strings.Contains(p.Message, "maxParticles") {
				saw3D = true
			}
		}
		if !saw2D || !saw3D {
			t.Fatalf("missing expected cutscene findings with file+line:\n%s", problems(rep))
		}
	})

	t.Run("component_particles_and_effect_deduplicated", func(t *testing.T) {
		reg := sceneformat.NewComponentRegistry()
		reg.MustRegister(sceneformat.ComponentType{
			Name: "vfx",
			Fields: []sceneformat.Field{
				{Name: "p", Kind: sceneformat.FieldResource, ResourceKind: "particles"},
				{Name: "e", Kind: sceneformat.FieldResource, ResourceKind: "effect"},
			},
		})
		fsys := fstest.MapFS{
			"fx/over.particles.yaml": {Data: []byte("version: 1\nmaxParticles: 4000000000\n")},
			"fx/over.effect.yaml":    {Data: []byte("version: 1\nemitters:\n  - config:\n      rate: -5\n")},
			"scenes/level.scene.yaml": {Data: []byte(`version: 2
layers:
  - name: actors
    objects:
      - id: hero
        components:
          vfx:
            p: fx/over.particles.yaml
            e: fx/over.effect.yaml
`)},
		}
		rep, err := assetcheck.CheckWith(fsys, assetcheck.Options{Components: reg})
		if err != nil {
			t.Fatalf("CheckWith: %v", err)
		}
		if len(rep.Problems) != 2 {
			t.Fatalf("got %d problems, want 2 (no duplicate standalone reports):\n%s", len(rep.Problems), problems(rep))
		}
		var sawP, sawE bool
		for _, p := range rep.Problems {
			if p.File == "scenes/level.scene.yaml" && strings.Contains(p.Message, "fx/over.particles.yaml:2:") {
				sawP = true
			}
			if p.File == "scenes/level.scene.yaml" && strings.Contains(p.Message, "fx/over.effect.yaml:4:") {
				sawE = true
			}
		}
		if !sawP || !sawE {
			t.Fatalf("missing expected component findings with file+line:\n%s", problems(rep))
		}
	})

	t.Run("standalone_effect_over_limit_reports_file_and_line", func(t *testing.T) {
		fsys := fstest.MapFS{
			"fx/bad.effect.yaml": {Data: []byte("version: 1\nemitters:\n  - config:\n      maxParticles: 4000000000\n")},
		}
		rep := mustCheck(t, fsys)
		if len(rep.Problems) != 1 {
			t.Fatalf("got %d problems, want 1:\n%s", len(rep.Problems), problems(rep))
		}
		p := rep.Problems[0]
		if p.File != "fx/bad.effect.yaml" || p.Line != 4 || !strings.Contains(p.Message, "maxParticles") {
			t.Fatalf("problem = %+v, want fx/bad.effect.yaml:4 naming maxParticles", p)
		}
	})
}
