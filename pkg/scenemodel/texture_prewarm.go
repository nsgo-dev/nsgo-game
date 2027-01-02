package scenemodel

import (
	"image"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// gltfPixels is an embedded glTF image decoded and scaled down to its texture's dimension cap. It depends on nothing but the texture's gltfTextureDigestKey.
type gltfPixels struct {
	img     image.Image
	encoded *EncodedImage
	hash    uint64
	hasHash bool
}

// maxTexturePrewarmWorkers bounds the images at full size that a dimension cap is about to shrink.
const maxTexturePrewarmWorkers = 8

// prewarmTextures decodes the images of the models doc's built objects draw with on all cores, for gltfTexture to find in b.pixels: decoding takes most of the time a build of textured models needs. The textures are still made, named and shared in the order the objects are built in, and an image that fails is decoded again there, where its error belongs.
func (b *builder) prewarmTextures(doc *sceneformat.SceneDoc, built map[string]*scene3d.Node) {
	a := b.assets
	if a == nil || runtime.GOMAXPROCS(0) < 2 {
		return
	}
	a.mu.Lock()
	packed, maxDim, perImage := a.packedImages, a.maxTexDim, a.maxTexDimFor != nil
	a.mu.Unlock()
	// Packed images stay encoded, and a caller's function may not be ready to be called from several goroutines.
	if packed || perImage {
		return
	}
	type request struct {
		doc     *gltf.Document
		model   string
		texture int
		srgb    bool
	}
	var requests []request
	seen := make(map[request]bool)
	for li := range doc.Layers {
		sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			if o.Model == "" || built[o.ID] == nil || o.Material != "" && !o.MaterialOverlay {
				return true
			}
			model, err := b.loadModel(o.Model)
			if err != nil {
				return true
			}
			// A model whose import settings replace materials needs fewer images.
			if f, err := b.loadImportSettings(o.Model); err != nil || f != nil && f.Model != nil && len(f.Model.Materials) > 0 {
				return true
			}
			for _, mi := range drawnMaterials(model, o) {
				m := &model.Materials[mi]
				for _, t := range [...]struct {
					ref  *gltf.TextureRef
					srgb bool
				}{{m.BaseColorTexture, true}, {m.MetallicRoughnessTexture, false}, {m.NormalTexture, false}, {m.OcclusionTexture, false}, {m.EmissiveTexture, true}} {
					if t.ref == nil {
						continue
					}
					r := request{doc: model, model: o.Model, texture: t.ref.TextureIndex, srgb: t.srgb && maxDim > 0}
					if !seen[r] {
						seen[r] = true
						requests = append(requests, r)
					}
				}
			}
			return true
		})
	}
	if len(requests) < 2 {
		return
	}
	type job struct {
		prep   preparedGLTFTexture
		image  int
		pixels *gltfPixels
	}
	jobs := make([]job, len(requests))
	parallelEach(len(requests), func(i int) {
		r := requests[i]
		t, img, err := gltfTextureImage(r.doc, r.texture)
		if err != nil || img < 0 {
			return
		}
		prep, err := prepareGLTFTexture(r.doc, t, img, false, maxDim, r.srgb)
		if err != nil || prep.ktx2 {
			return
		}
		jobs[i] = job{prep: prep, image: img}
	})
	// Images two models share are decoded once, and those the assets have from an earlier build not at all.
	todo := make(map[gltfTextureDigestKey]*job, len(jobs))
	var unique []*job
	a.mu.Lock()
	for i := range jobs {
		j := &jobs[i]
		if j.prep.raw == nil || todo[j.prep.digestKey] != nil || a.gltfTexturesByDigest[j.prep.digestKey] != nil {
			continue
		}
		todo[j.prep.digestKey] = j
		unique = append(unique, j)
	}
	a.mu.Unlock()
	parallelEach(len(unique), func(i int) {
		if px, err := decodeGLTFPixels(unique[i].image, unique[i].prep); err == nil {
			unique[i].pixels = px
		}
	})
	b.pixels = make(map[gltfTextureDigestKey]*gltfPixels, len(unique))
	for _, j := range unique {
		if j.pixels != nil {
			b.pixels[j.prep.digestKey] = j.pixels
		}
	}
}

// drawnMaterials returns the materials of the meshes o draws of its model, each once.
func drawnMaterials(doc *gltf.Document, o *sceneformat.ObjectDoc) []int {
	var mats []int
	seenMat, seenMesh, seenNode := make(map[int]bool), make(map[int]bool), make(map[int]bool)
	mesh := func(mi int) {
		if mi < 0 || mi >= len(doc.Meshes) || seenMesh[mi] {
			return
		}
		seenMesh[mi] = true
		for pi := range doc.Meshes[mi].Primitives {
			if m := doc.Meshes[mi].Primitives[pi].Material; m >= 0 && m < len(doc.Materials) && !seenMat[m] {
				seenMat[m] = true
				mats = append(mats, m)
			}
		}
	}
	var node func(ni int)
	node = func(ni int) {
		if ni < 0 || ni >= len(doc.Nodes) || seenNode[ni] {
			return
		}
		seenNode[ni] = true
		if n := &doc.Nodes[ni]; n.IsDrawable() {
			mesh(n.Mesh)
		}
		for _, c := range doc.Nodes[ni].Children {
			node(c)
		}
	}
	switch {
	case o.ModelMesh != "":
		mesh(FindMesh(doc, o.ModelMesh))
	case o.ModelNode != "":
		node(FindNode(doc, o.ModelNode))
	default:
		for _, r := range sceneRoots(doc) {
			node(r)
		}
	}
	return mats
}

// parallelEach calls fn for every index below n from several goroutines and returns when all calls have.
func parallelEach(n int, fn func(i int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(n, runtime.GOMAXPROCS(0), maxTexturePrewarmWorkers) {
		wg.Go(func() {
			for i := next.Add(1) - 1; i < int64(n); i = next.Add(1) - 1 {
				fn(int(i))
			}
		})
	}
	wg.Wait()
}
