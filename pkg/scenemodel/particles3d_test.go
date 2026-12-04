package scenemodel

import (
	"errors"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
)

const testParticles3D = `version: 1
rate: 10
maxParticles: 32
lifetimeMin: 2s
lifetimeMax: 2s
speedMin: 1
speedMax: 1
direction: {x: 1}
seed: 7
`

func particles3DScene(autostart bool) *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
			ID:          "sparks",
			Particles3D: &sceneformat.Particles3DRef{File: "fx/sparks.particles3d.yaml", Autostart: autostart},
		}}}},
	}
}

func particleAssets() *Assets {
	return NewAssets(fstest.MapFS{"fx/sparks.particles3d.yaml": &fstest.MapFile{Data: []byte(testParticles3D)}})
}

func TestBuildParticles3DConstructsAndControlsEmitter(t *testing.T) {
	built, err := Build(particles3DScene(false), scene3d.NewNode("root"), particleAssets())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Emitters3D) != 1 || built.Emitters3D[0].Object != "sparks" {
		t.Fatalf("Emitters3D = %#v", built.Emitters3D)
	}
	built.StepParticles(time.Second)
	if got := len(built.Emitters3D[0].Emitter.AppendParticles(nil)); got != 0 {
		t.Fatalf("stopped emitter spawned %d particles", got)
	}
	if err := built.StartEmitter("sparks"); err != nil {
		t.Fatalf("StartEmitter: %v", err)
	}
	built.StepParticles(time.Second)
	if got := len(built.Emitters3D[0].Emitter.AppendParticles(nil)); got == 0 {
		t.Fatal("started emitter stayed empty")
	}
	if err := built.StopEmitter("sparks"); err != nil {
		t.Fatalf("StopEmitter: %v", err)
	}
	if err := built.StartEmitter("missing"); !errors.Is(err, errEmitterNotFound) {
		t.Fatalf("StartEmitter missing error = %v", err)
	}
}

func TestBuildParticles3DErrorPointsAtFile(t *testing.T) {
	doc := particles3DScene(true)
	doc.Layers[0].Objects[0].Particles3D.File = "fx/missing.particles3d.yaml"
	_, err := Build(doc, scene3d.NewNode("root"), particleAssets())
	var fieldErr *sceneformat.FieldError
	if !errors.As(err, &fieldErr) {
		t.Fatalf("Build error = %v, want FieldError", err)
	}
	want := []string{"layers", "0", "objects", "0", "particles3d", "file"}
	if !slices.Equal(fieldErr.Path, want) {
		t.Fatalf("FieldError.Path = %q, want %q", fieldErr.Path, want)
	}
}

func TestBuildParticles3DWorldParticlesSurviveNodeMove(t *testing.T) {
	world := scene3d.NewScene()
	built, err := Build(particles3DScene(true), world.Root(), particleAssets())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.StepParticles(time.Second)
	parts := built.Emitters3D[0].Emitter.AppendParticles(nil)
	if len(parts) == 0 {
		t.Fatal("autostart emitter stayed empty")
	}
	before := parts[0].Position
	node := built.Objects["sparks"]
	node.SetPosition(node.Local.Pos.Add(math3d.Vec3{X: 10}))
	after := built.Emitters3D[0].Emitter.AppendParticles(nil)[0].Position
	if before != after {
		t.Fatalf("world particle moved with emitter: before=%v after=%v", before, after)
	}
}

func TestSeekParticlesIsDeterministic(t *testing.T) {
	a, err := Build(particles3DScene(true), scene3d.NewNode("a"), particleAssets())
	if err != nil {
		t.Fatalf("Build a: %v", err)
	}
	b, err := Build(particles3DScene(true), scene3d.NewNode("b"), particleAssets())
	if err != nil {
		t.Fatalf("Build b: %v", err)
	}
	step := 100 * time.Millisecond
	a.SeekParticles(time.Second, step)
	b.SeekParticles(time.Second, step)
	pa := a.Emitters3D[0].Emitter.AppendParticles(nil)
	pb := b.Emitters3D[0].Emitter.AppendParticles(nil)
	if len(pa) != len(pb) {
		t.Fatalf("particle counts differ: %d != %d", len(pa), len(pb))
	}
	for i := range pa {
		if pa[i] != pb[i] {
			t.Fatalf("particle %d differs: %#v != %#v", i, pa[i], pb[i])
		}
	}
}
