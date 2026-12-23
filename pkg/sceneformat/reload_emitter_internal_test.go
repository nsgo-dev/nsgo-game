package sceneformat

import (
	"math"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/particles"
)

func TestReloadEmitterConfigKeepsObjectTransformAndReordersOnZ(t *testing.T) {
	fsys := fstest.MapFS{}
	for name, z := range map[string]int{"fx/a.particles.yaml": 0, "fx/b.particles.yaml": 2} {
		data, err := particles.MarshalConfigYAML(particles.Config{Z: z, MaxParticles: 1})
		if err != nil {
			t.Fatal(err)
		}
		fsys[name] = &fstest.MapFile{Data: data}
	}
	doc := &SceneDoc{
		Version: CurrentVersion,
		Name:    "Reload",
		Layers: []LayerDoc{{
			Name: "fx",
			Objects: []ObjectDoc{
				{ID: "a", X: 10, Y: 20, Rotation: 0.5, Particles: &ParticlesRef{File: "fx/a.particles.yaml"}},
				{ID: "b", Particles: &ParticlesRef{File: "fx/b.particles.yaml"}},
				{ID: "c", Z: 5, Particles: &ParticlesRef{File: "fx/a.particles.yaml"}},
			},
		}, {
			Name: "nested",
			Objects: []ObjectDoc{{
				ID: "parent", Z: 4,
				Children: []ObjectDoc{{ID: "child", Z: 1, ZAsRelative: true, Particles: &ParticlesRef{File: "fx/a.particles.yaml"}}},
			}},
		}},
	}
	built, err := Build(doc, FSAssets{FS: fsys})
	if err != nil {
		t.Fatal(err)
	}
	layer := built.Layer("fx")
	order := func() []string {
		var ids []string
		for _, it := range layer.drawItems {
			if it.emitter != nil {
				ids = append(ids, it.emitter.ID)
			}
		}
		return ids
	}
	if got := order(); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("built draw order = %v, want [a b c]", got)
	}

	a, c := built.Object("a"), built.Object("c")
	a.Emitter.X, a.Emitter.Y = 11, 21
	if !built.ReloadEmitterConfig(a, particles.Config{Rotation: 0.25, Z: 3, X: 99, Y: 99, MaxParticles: 1}) {
		t.Fatal("ReloadEmitterConfig(a) = false")
	}
	near := func(v, want float32) bool { return math.Abs(float64(v-want)) < 1e-6 }
	if a.Emitter.X != 11 || a.Emitter.Y != 21 || !near(a.Emitter.Rotation, 0.75) || a.Emitter.Z != 3 {
		t.Fatalf("reloaded a = (%v, %v, rot %v, z %d), want (11, 21, rot 0.75, z 3)", a.Emitter.X, a.Emitter.Y, a.Emitter.Rotation, a.Emitter.Z)
	}
	if got := order(); !slices.Equal(got, []string{"b", "a", "c"}) {
		t.Fatalf("draw order after a's z became 3 = %v, want [b a c]", got)
	}
	if !a.Sync() || !near(a.Emitter.Rotation, 0.75) {
		t.Fatalf("rotation after Sync = %v, want 0.75", a.Emitter.Rotation)
	}
	if got := slices.IndexFunc(layer.drawables, func(dr layerDrawable) bool { return dr.emitter == a }); got != 1 || layer.drawables[got].z != 3 {
		t.Fatalf("a's drawable at %d, want index 1 with z 3", got)
	}

	if !built.ReloadEmitterConfig(c, particles.Config{Z: 1, MaxParticles: 1}) || c.Emitter.Z != 5 {
		t.Fatalf("reloaded c Z = %d, want its object z override 5", c.Emitter.Z)
	}
	if got := order(); !slices.Equal(got, []string{"b", "a", "c"}) {
		t.Fatalf("draw order after reloading c = %v, want [b a c]", got)
	}
	child := built.Object("child")
	if child.Emitter.Z != 5 {
		t.Fatalf("built child Z = %d, want parent z 4 plus relative z 1", child.Emitter.Z)
	}
	if !built.ReloadEmitterConfig(child, particles.Config{Z: 2, MaxParticles: 1}) || child.Emitter.Z != 5 {
		t.Fatalf("reloaded child Z = %d, want its relative world z 5", child.Emitter.Z)
	}

	if built.ReloadEmitterConfig(&BuiltObject{}, particles.Config{}) {
		t.Fatal("ReloadEmitterConfig on an object without an emitter = true")
	}
}
