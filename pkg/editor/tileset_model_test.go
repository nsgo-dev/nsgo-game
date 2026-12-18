package editor

import (
	"io/fs"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
)

type modelFileResolver map[string]string

func (modelFileResolver) Atlas(string) (*sprite.Atlas, error) { return nil, fs.ErrNotExist }

func (r modelFileResolver) ReadFile(p string) ([]byte, error) {
	s, ok := r[p]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return []byte(s), nil
}

// The editor wraps a FileResolver-only Resolver in liveTilesetResolver whenever a scene is open, so its Model must load OBJ and STL files as scenemodel.Assets does, not only glTF.
func TestLiveTilesetResolverLoadsSTLModel(t *testing.T) {
	r := &liveTilesetResolver{inner: modelFileResolver{"models/tri.stl": "solid tri\nfacet normal 0 0 1\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 0\nendloop\nendfacet\nendsolid tri\n"}}
	doc, err := r.Model("models/tri.stl")
	if err != nil {
		t.Fatalf("Model(models/tri.stl): %v", err)
	}
	if len(doc.Meshes) != 1 || doc.Meshes[0].Name != "tri" {
		t.Fatalf("Model(models/tri.stl) meshes = %+v, want one mesh named tri", doc.Meshes)
	}
}
