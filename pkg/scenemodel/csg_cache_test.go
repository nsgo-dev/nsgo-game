package scenemodel

import (
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestCSGSubtreeHashCache(t *testing.T) {
	ClearCSGCache()
	yamlA := `version: 4
layers:
  - name: world
    objects:
      - id: room
        csg: {op: union}
        children:
          - id: a
            csg: {shape: box, size: [4, 3, 4]}
          - id: b
            csg: {shape: box, size: [3.6, 2.8, 3.6], op: subtract}
`
	docA, err := sceneformat.Parse([]byte(yamlA))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Build(docA, scene3d.NewNode("r1"), nil); err != nil {
		t.Fatal(err)
	}
	h1, m1 := csgCacheStats()
	if h1 != 0 || m1 != 1 {
		t.Fatalf("after first build: hits=%d misses=%d, want 0/1", h1, m1)
	}

	// Second build of identical subtree must hit cache without rebuilding.
	if _, err := Build(docA, scene3d.NewNode("r2"), nil); err != nil {
		t.Fatal(err)
	}
	h2, m2 := csgCacheStats()
	if h2 != 1 || m2 != 1 {
		t.Fatalf("after second identical build: hits=%d misses=%d, want 1/1", h2, m2)
	}

	// Changing a child dimension must miss and rebuild.
	docB := docA.Clone()
	docB.Layers[0].Objects[0].Children[1].CSG.Size = [3]float32{3.4, 2.8, 3.6}
	if _, err := Build(docB, scene3d.NewNode("r3"), nil); err != nil {
		t.Fatal(err)
	}
	h3, m3 := csgCacheStats()
	if h3 != 1 || m3 != 2 {
		t.Fatalf("after modified build: hits=%d misses=%d, want 1/2", h3, m3)
	}
}

func TestCSGSubtreeCacheConcurrent(t *testing.T) {
	ClearCSGCache()
	yamlSrc := `version: 4
layers:
  - name: world
    objects:
      - id: room
        csg: {op: union, collision: true}
        children:
          - id: a
            csg: {shape: box, size: [4, 3, 4]}
          - id: b
            csg: {shape: box, size: [3.6, 2.8, 3.6], op: subtract}
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatal(err)
	}
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Go(func() {
			for range 4 {
				if _, err := Build(doc, scene3d.NewNode("r"), nil); err != nil {
					errs <- err
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Build failed: %v", err)
	}
	hits, misses := csgCacheStats()
	if hits+misses != workers*4 {
		t.Fatalf("hits+misses = %d, want %d", hits+misses, workers*4)
	}
	if hits == 0 {
		t.Fatalf("expected cache hits across concurrent builds, got hits=%d misses=%d", hits, misses)
	}
}

func TestCSGPolygonHolesCacheInvalidation(t *testing.T) {
	ClearCSGCache()
	yamlSrc := `version: 4
layers:
  - name: world
    objects:
      - id: washer
        csg:
          shape: polygon
          mode: depth
          depth: 0.3
          points: [[-1, -1], [1, -1], [1, 1], [-1, 1]]
          holes:
            - [[-0.4, -0.4], [-0.4, 0.4], [0.4, 0.4], [0.4, -0.4]]
`
	docA, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatal(err)
	}
	builtA, err := Build(docA, scene3d.NewNode("r1"), nil)
	if err != nil {
		t.Fatal(err)
	}
	h1, m1 := csgCacheStats()
	if h1 != 0 || m1 != 1 {
		t.Fatalf("after first build: hits=%d misses=%d, want 0/1", h1, m1)
	}

	// Identical polygon with holes hits the cache.
	if _, err := Build(docA, scene3d.NewNode("r2"), nil); err != nil {
		t.Fatal(err)
	}
	h2, m2 := csgCacheStats()
	if h2 != 1 || m2 != 1 {
		t.Fatalf("after identical build: hits=%d misses=%d, want 1/1", h2, m2)
	}

	// Editing one hole point must miss the cache and rebuild a different mesh.
	docB := docA.Clone()
	docB.Layers[0].Objects[0].CSG.Holes[0][2] = [2]float32{0.6, 0.6}
	builtB, err := Build(docB, scene3d.NewNode("r3"), nil)
	if err != nil {
		t.Fatal(err)
	}
	h3, m3 := csgCacheStats()
	if h3 != 1 || m3 != 2 {
		t.Fatalf("after editing one hole point: hits=%d misses=%d, want 1/2", h3, m3)
	}
	if len(builtA.Drawables) != 1 || len(builtB.Drawables) != 1 || len(builtA.Drawables[0].Parts) == 0 || len(builtB.Drawables[0].Parts) == 0 {
		t.Fatalf("expected built washer drawables/parts, got %d and %d", len(builtA.Drawables), len(builtB.Drawables))
	}
	if builtA.Drawables[0].Parts[0].Mesh.Positions[0] == builtB.Drawables[0].Parts[0].Mesh.Positions[0] &&
		len(builtA.Drawables[0].Parts[0].Mesh.Positions) == len(builtB.Drawables[0].Parts[0].Mesh.Positions) {
		same := true
		for i, p := range builtA.Drawables[0].Parts[0].Mesh.Positions {
			if p != builtB.Drawables[0].Parts[0].Mesh.Positions[i] {
				same = false
				break
			}
		}
		if same {
			t.Fatal("expected different mesh positions after editing hole point")
		}
	}
}
