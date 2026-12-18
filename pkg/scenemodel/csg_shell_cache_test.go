package scenemodel

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// TestCSGShellInvalidatesCache rebuilds a shelled primitive when its shell's thickness or open caps change, or when the shell is removed, instead of reusing the cached mesh.
func TestCSGShellInvalidatesCache(t *testing.T) {
	ClearCSGCache()
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers: [{name: world, objects: [{id: cup, csg: {shape: cylinder, radius: 0.5, height: 1, shell: {thickness: 0.05}}}]}]\n"))
	if err != nil {
		t.Fatal(err)
	}
	build := func(d *sceneformat.SceneDoc) {
		t.Helper()
		if _, err := Build(d, scene3d.NewNode("root"), nil); err != nil {
			t.Fatal(err)
		}
	}
	build(doc)
	build(doc)
	if hits, misses := csgCacheStats(); hits != 1 || misses != 1 {
		t.Fatalf("identical builds: hits=%d misses=%d, want 1/1", hits, misses)
	}
	edits := []func(c *sceneformat.CSGDoc){
		func(c *sceneformat.CSGDoc) { c.Shell.Thickness = 0.1 },
		func(c *sceneformat.CSGDoc) { c.Shell.Open = []string{"top"} },
		func(c *sceneformat.CSGDoc) { c.Shell.Open = []string{"top", "bottom"} },
		func(c *sceneformat.CSGDoc) { c.Shell = nil },
	}
	for i, edit := range edits {
		next := doc.Clone()
		edit(next.Layers[0].Objects[0].CSG)
		build(next)
		doc = next
		if hits, misses := csgCacheStats(); hits != 1 || misses != uint64(i+2) {
			t.Fatalf("after edit %d: hits=%d misses=%d, want 1/%d", i, hits, misses, i+2)
		}
	}
}
