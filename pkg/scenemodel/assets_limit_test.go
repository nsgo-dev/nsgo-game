package scenemodel_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestAssetsMaxDecodedBytes: a model over the cap fails to load and to build, loads once the cap is raised, and zero is the default cap again.
func TestAssetsMaxDecodedBytes(t *testing.T) {
	fsys := fstest.MapFS{"model.glb": {Data: buildGLBWithLines(t)}}
	assets := scenemodel.NewAssets(fsys).MaxDecodedBytes(16)
	if _, err := assets.Model("model.glb"); err == nil || !strings.Contains(err.Error(), "safety limit") {
		t.Fatalf("a model over the cap loads with error %v", err)
	}
	doc := &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "model", Model: "model.glb"}}}}}
	if _, err := scenemodel.Build(doc, scene3d.NewNode("root"), assets); err == nil || !strings.Contains(err.Error(), "safety limit") {
		t.Fatalf("a scene with a model over the cap builds with error %v", err)
	}
	if _, err := scenemodel.Build(doc, scene3d.NewNode("root"), assets.MaxDecodedBytes(2*gltf.DefaultMaxDecodedBytes)); err != nil {
		t.Fatalf("the cap is raised: %v", err)
	}
	if _, err := scenemodel.NewAssets(fsys).MaxDecodedBytes(16).MaxDecodedBytes(0).Model("model.glb"); err != nil {
		t.Fatalf("zero keeps the default cap: %v", err)
	}
}
