package editor

import (
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestScene3DAssetsBuildsParticles3D builds a scene with a particles3d object through the editor's resolver, which loads the particle file from the project's files when neither ModelResolver nor Resolver loads it.
func TestScene3DAssetsBuildsParticles3D(t *testing.T) {
	files := scenemodel.NewAssets(fstest.MapFS{"fx/sparks.particles3d.yaml": &fstest.MapFile{Data: []byte("version: 1\nrate: 10\nmaxParticles: 8\nseed: 3\n")}})
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
			ID:          "sparks",
			Particles3D: &sceneformat.Particles3DRef{File: "fx/sparks.particles3d.yaml", Autostart: true},
		}}}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scene3DAssets{files: files})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Emitters3D) != 1 || built.Emitters3D[0].Object != "sparks" || built.Emitters3D[0].Emitter.Seed != 3 {
		t.Fatalf("Emitters3D = %#v", built.Emitters3D)
	}
}
