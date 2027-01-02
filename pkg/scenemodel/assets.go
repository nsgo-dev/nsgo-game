package scenemodel

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // decode the JPEG textures material files name
	_ "image/png"  // decode the PNG textures material files name
	"io"
	"io/fs"
	pathpkg "path"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	_ "golang.org/x/image/webp" // decode the WebP textures material files name

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/lfs"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// maxTextureFileBytes bounds raw texture file reads in Assets so untrusted or corrupt inputs cannot trigger unbounded allocations.
const maxTextureFileBytes = 128 << 20

// maxShaderFileBytes bounds custom shader source file reads in Assets.
const maxShaderFileBytes = 4 << 20

// ModelResolver loads the glTF models objects name in sceneformat.ObjectDoc.Model, as sceneformat.MaterialResolver loads their material files. path is the slash-separated path from the project root that the scene file writes, such as "models/crate.glb". A resolver that returns the same document for the same path lets every object that names it share its decoded textures.
//
// The ModelResolver given to Build, BuildObject or BuildPrefab may also implement sceneformat.MaterialResolver, to resolve the material files objects name in ObjectDoc.Material, ShaderResolver, to load the custom .wgsl or .kage shader files named by resource.Material.Shader, ImageResolver, to load the PNG or JPEG textures those material files name, KTX2Resolver, to load the KTX2 textures those material files name, GridMapResolver, to load the 3D grid maps objects name in ObjectDoc.GridMap, TerrainResolver, to load the 3D terrains objects name in ObjectDoc.Terrain, ImportSettingsResolver, to read a model's *.import.yaml sidecar for LOD definitions, HDRResolver, to load Radiance .hdr sky panoramas named in EnvironmentDoc.Sky.HDR, LUTResolver, to load color LUTs named in EnvironmentDoc.Adjustments.LUT, LightProbeGridResolver, to load baked light probe grids, LightmapSidecarResolver, to load baked *.lightmaps.yaml sidecars, BytesResolver, to read raw UV2 buffer files and the font files of CSG text shapes, and sceneformat.SceneResolver, to load prefab or instanced scene files. Assets implements all of them, as well as sceneformat.TerrainResolver so heightfield colliders share the same decoded heightmap.
type ModelResolver interface {
	Model(path string) (*gltf.Document, error)
}

// Particles3DResolver loads a versioned 3D particle emitter definition named by a scene object.
type Particles3DResolver interface {
	Particles3D(path string) (particles.Emitter3DConfig, error)
}

// EffectResolver loads a versioned particle effect definition (*.effect.yaml) named by a scene object.
type EffectResolver interface {
	Effect(path string) (*particles.Effect, error)
}

// GridMapResolver loads the 3D grid map files objects name in sceneformat.ObjectDoc.GridMap.
// path is the slash-separated path from the project root that the scene file writes, such as "levels/dungeon.gridmap.yaml".
type GridMapResolver interface {
	GridMap(path string) (*world3d.GridMapDoc, error)
}

// TerrainAsset holds a loaded *.terrain.yaml definition, its decoded heightmap
// (including any splat and foliage density maps), and its validated
// render3d.TerrainMaterial.
type TerrainAsset struct {
	Doc       *world3d.TerrainDoc
	Heightmap *world3d.Heightmap
	Material  render3d.TerrainMaterial
}

// TerrainResolver loads the 3D terrain files objects name in sceneformat.ObjectDoc.Terrain.
// path is the slash-separated path from the project root that the scene file writes, such as "worlds/island.terrain.yaml".
type TerrainResolver interface {
	TerrainAsset(path string) (*TerrainAsset, error)
}

// ImageResolver loads the image at path, a slash-separated path from the project root, for the texture of a material file (resource.Material.Texture).
type ImageResolver interface {
	Image(path string) (image.Image, error)
}

// KTX2Resolver loads the raw KTX2 container bytes at path, a slash-separated path from the project root, for a compressed texture named by a material file (such as "textures/stone.ktx2").
type KTX2Resolver interface {
	KTX2(path string) ([]byte, error)
}

// ImportSettingsResolver loads the *.import.yaml sidecar of the model at modelPath, a slash-separated path from the project root such as "models/tree.glb". It returns (nil, nil) when the model has no sidecar file.
type ImportSettingsResolver interface {
	ImportSettings(modelPath string) (*importsettings.File, error)
}

// HDRResolver loads the Radiance .hdr image at path, a slash-separated path from the project root, for an HDR sky (sceneformat.SkyDoc.HDR) or a baked reflection probe cubemap (sceneformat.ReflectionProbeDoc.Cubemap).
type HDRResolver interface {
	HDR(path string) (*render3d.HDRImage, error)
}

// LightProbeGridResolver loads the baked light probe grid YAML file at path, a slash-separated path from the project root, for a scene object's light probe grid (sceneformat.LightProbeGridDoc.Data).
type LightProbeGridResolver interface {
	LightProbeGrid(path string) (*render3d.LightProbeGrid, error)
}

// LUTResolver loads a color lookup table (.cube, .3dl, or 2D horizontal strip image) at path, a slash-separated path from the project root, for sceneformat.ColorAdjustDoc.LUT, returning a validated N*N × N RGBA8 strip image ready for render3d.UploadLUTImage.
type LUTResolver interface {
	LUT(path string) (*image.NRGBA, error)
}

// LightmapSidecarResolver loads a baked scene lightmap sidecar YAML file at path (*.lightmaps.yaml), a slash-separated path from the project root.
type LightmapSidecarResolver interface {
	LightmapSidecar(path string) (*render3d.LightmapSidecarDoc, error)
}

// ShaderResolver loads the shader source bytes at path, a slash-separated path from the project root, for a material file's custom .wgsl or .kage shader (resource.Material.Shader).
type ShaderResolver interface {
	Shader(path string) ([]byte, error)
}

// ShaderGraphResolver loads a validated *.shadergraph.yaml file at path, a slash-separated path from the project root, for a material file's declarative shader graph (resource.Material.ShaderGraph).
type ShaderGraphResolver interface {
	ShaderGraph(path string) (*render3d.ShaderGraph, error)
}

// BytesResolver reads raw binary asset bytes at path, a slash-separated path from the project root, such as a generated UV2 .bin buffer referenced by a lightmap sidecar or the .ttf or .otf font a CSG text shape names (sceneformat.CSGDoc.Font).
type BytesResolver interface {
	Bytes(path string) ([]byte, error)
}

// Assets loads models, scenes and prefabs, grid maps, terrains, material files, custom shaders, images, KTX2 textures, model import sidecars, Radiance HDR panoramas/cubemaps, color LUTs, baked light probe grids, baked lightmap sidecars and binary buffers from a project's files, such as os.DirFS(projectRoot) or an embed.FS, and keeps each one it loaded (along with decoded glTF and material textures), so it serves Build, BuildObject and BuildPrefab as a ModelResolver, a sceneformat.SceneResolver, a GridMapResolver, a TerrainResolver, a sceneformat.TerrainResolver, a sceneformat.MaterialResolver, a ShaderResolver, an ImageResolver, a KTX2Resolver, an ImportSettingsResolver, an HDRResolver, a LUTResolver, a LightProbeGridResolver, a LightmapSidecarResolver and a BytesResolver. Models load with gltf.LoadModelFS, so .gltf files read separate buffers and images from beside them and OBJ/STL files are converted in memory; scenes and prefabs parse with sceneformat.ParseWith; grid maps parse with world3d.ParseGridMapWith; terrains load with world3d.LoadTerrainFS and render3d.TerrainMaterialFromDoc; material files load through a resource.Library, which shares one value per path; custom shader files load as raw UTF-8 bytes; images decode as PNG or JPEG while KTX2 textures are validated and kept encoded for render3d.LoadKTX2; sidecars load through importsettings.Parse; HDR skies and reflection probes decode with render3d.DecodeHDR; .cube, .3dl, and strip LUTs decode via render3d.LoadCubeLUT, render3d.Load3DLLUT, or image.Decode; light probe grids load with render3d.LoadLightProbeGridFS; lightmap sidecars load with render3d.LoadLightmapSidecarFS.
//
// Its methods are safe to call from any goroutine.
type Assets struct {
	fsys      fs.FS
	materials *resource.Library

	mu                   sync.Mutex
	cacheGen             uint64
	models               map[string]*gltf.Document
	modelInflight        map[string]*modelLoadCall
	scenes               map[string]*sceneformat.SceneDoc
	gridMaps             map[string]*world3d.GridMapDoc
	terrains             map[string]*TerrainAsset
	shaders              map[string][]byte
	shaderGraphs         map[string]*render3d.ShaderGraph
	images               map[cachedImageKey]image.Image
	encodedImages        map[cachedImageKey]cachedEncodedImage
	ktx2s                map[string][]byte
	sidecars             map[string]*importsettings.File
	sidecarLoaded        map[string]bool
	hdrs                 map[string]*render3d.HDRImage
	luts                 map[string]*image.NRGBA
	lightProbes          map[string]*render3d.LightProbeGrid
	lightmapSidecars     map[string]*render3d.LightmapSidecarDoc
	rawBytes             map[string][]byte
	gltfTextures         map[textureKey]*Texture
	gltfTexturesByDigest map[gltfTextureDigestKey]*Texture
	fileTextures         map[fileTexKey]*Texture
	simplifiedMeshes     map[meshKey]render3d.Mesh
	simplifyHits         uint64
	simplifyMisses       uint64
	packedImages         bool
	maxTexDim            int
	maxTexDimFor         func(modelPath, imageName string) int
	maxDecodedBytes      uint64

	primMu                sync.RWMutex
	primCacheGen          uint64
	gltfPrimMeshes        map[gltfPrimMeshKey]cachedGLTFPrimMesh
	gltfPrimInflight      map[gltfPrimMeshKey]*primMeshCall
	gltfPrimMorphMeshes   map[gltfPrimMeshKey]cachedGLTFPrimMorphMesh
	gltfPrimMorphInflight map[gltfPrimMeshKey]*primMorphMeshCall
	gltfPrimSkins         map[gltfPrimSkinKey]*PartSkin
	gltfSkinLoss          map[gltfPrimKey]render3d.SkinInfluenceLoss
	gltfSkinBindBounds    map[skinBindBoundsKey]skinBindBoundsEntry
	primMeshHits          atomic.Uint64
	primMeshMisses        atomic.Uint64
	primMorphHits         atomic.Uint64
	primMorphMisses       atomic.Uint64
	primTangentGens       atomic.Uint64
	primSkinHits          atomic.Uint64
	primSkinMisses        atomic.Uint64
	skinLossHits          atomic.Uint64
	skinLossMisses        atomic.Uint64
	skinBoundsHits        atomic.Uint64
	skinBoundsMisses      atomic.Uint64
}

// KeepImagesPacked makes a leave the pictures inside glTF models packed, as [render3d.EncodedImage]s, and returns a. Without it each of them is decoded while Build runs and stays decoded in memory for the life of a and of every Built scene, next to the texture on the GPU; with it a [Renderer] decodes a few at a time, each for its upload alone. A picture that is damaged behind its header then fails NewRenderer instead of Build, and a scene added again is decoded again.
//
// Call it before the first Build. It changes nothing for KTX2 textures, which always stay packed, and for the textures of material files.
func (a *Assets) KeepImagesPacked() *Assets {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.packedImages = true
	return a
}

// MaxTextureDimension caps the width and height of decoded glTF and material
// file textures loaded through a to at most maxDim pixels, preserving aspect
// ratio, and returns a. Values <= 0 disable capping (the default).
//
// Oversized images are resampled cleanly with an area-weighted box filter (in
// linear light for sRGB color textures and linearly for data maps) so GPU
// texture memory and mip chains scale down proportionally. KTX2 compressed
// textures, OpenEXR/HDR images, and LUTs are unchanged.
//
// Call it before the first Build. It works in both default decoded mode and
// with [Assets.KeepImagesPacked] (including background unpackAhead and
// SceneUploader streaming). For per-model or per-texture caps, see
// [Assets.MaxTextureDimensionFor].
func (a *Assets) MaxTextureDimension(maxDim int) *Assets {
	a.mu.Lock()
	defer a.mu.Unlock()
	if maxDim < 0 {
		maxDim = 0
	}
	a.maxTexDim = maxDim
	return a
}

// MaxDecodedBytes caps the decoded geometry of each glTF model a loads at n bytes, as [gltf.LoadOptions.MaxDecodedBytes] does, and returns a. Zero, the default, keeps [gltf.DefaultMaxDecodedBytes]; raise it for models you trust that are larger, such as a baked simulation with a mesh for every frame.
//
// Call it before the first Build. A model a holds already stays loaded.
func (a *Assets) MaxDecodedBytes(n uint64) *Assets {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.maxDecodedBytes = n
	return a
}

// MaxTextureDimensionFor installs a per-texture dimension cap callback on a
// and returns a.
//
// For each glTF image, fn is called with the model's slash-separated path
// (such as "models/hero.glb") and the glTF image's name (image.Name, falling
// back to an external non-data URI when unnamed, or "" for unnamed embedded
// images). For each material-file or external image loaded through a (via
// [Assets.Image] or material files during Build), fn is called with modelPath
// "" and imageName set to the image's slash-separated project path (such as
// "textures/wall.png").
//
// Precedence:
//   - A return value > 0 overrides [Assets.MaxTextureDimension] for that
//     texture (whether smaller or larger than the global cap).
//   - A return value <= 0 (or a nil callback) falls back to the global
//     [Assets.MaxTextureDimension] (0 means uncapped).
//
// Passing nil clears the callback. Call it before the first Build. It works in
// both default decoded mode and with [Assets.KeepImagesPacked] (including
// background unpackAhead and SceneUploader streaming). KTX2 compressed
// textures, OpenEXR/HDR images, and LUTs are unchanged.
func (a *Assets) MaxTextureDimensionFor(fn func(modelPath, imageName string) int) *Assets {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.maxTexDimFor = fn
	return a
}

// resolveMaxTexDim computes the effective texture dimension cap for
// (modelPath, imageName). Must be called without holding a.mu.
func (a *Assets) resolveMaxTexDim(modelPath, imageName string) int {
	a.mu.Lock()
	globalMax := a.maxTexDim
	fn := a.maxTexDimFor
	a.mu.Unlock()
	if fn != nil {
		if d := fn(modelPath, imageName); d > 0 {
			return d
		}
	}
	return globalMax
}

func gltfImageCallbackName(img gltf.Image) string {
	if img.Name != "" {
		return img.Name
	}
	if img.URI != "" && !strings.HasPrefix(img.URI, "data:") {
		return img.URI
	}
	return ""
}

type modelLoadCall struct {
	done chan struct{}
	doc  *gltf.Document
	err  error
}

type primMeshCall struct {
	done  chan struct{}
	entry cachedGLTFPrimMesh
	err   error
}

type primMorphMeshCall struct {
	done  chan struct{}
	entry cachedGLTFPrimMorphMesh
	err   error
}

type gltfPrimCacheStats struct {
	MeshHits         uint64
	MeshMisses       uint64
	TangentGens      uint64
	SkinHits         uint64
	SkinMisses       uint64
	SkinLossHits     uint64
	SkinLossMisses   uint64
	SkinBoundsHits   uint64
	SkinBoundsMisses uint64
}

var (
	errPrimMeshPanicked  = errors.New("scenemodel: primitive mesh build panicked")
	errModelLoadPanicked = errors.New("scenemodel: model load panicked")
)

// NewAssets returns Assets that read from fsys, rooted at the project root.
func NewAssets(fsys fs.FS) *Assets {
	return &Assets{
		fsys:      fsys,
		materials: resource.NewLibrary(fsys),
		models:    make(map[string]*gltf.Document),
	}
}

// Clear drops every cached asset, decoded texture, simplified LOD mesh, and
// built glTF primitive mesh, tangent, skin influence, skin influence loss, and
// bind-pose bounds entry from a so subsequent loads and builds re-read files
// from a's file system and rebuild derived geometry cleanly.
func (a *Assets) Clear() {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.cacheGen++
	clear(a.models)
	clear(a.modelInflight)
	clear(a.scenes)
	clear(a.gridMaps)
	clear(a.terrains)
	clear(a.shaders)
	clear(a.shaderGraphs)
	clear(a.images)
	clear(a.encodedImages)
	clear(a.ktx2s)
	clear(a.sidecars)
	clear(a.sidecarLoaded)
	clear(a.hdrs)
	clear(a.luts)
	clear(a.lightProbes)
	clear(a.lightmapSidecars)
	clear(a.rawBytes)
	clear(a.gltfTextures)
	clear(a.gltfTexturesByDigest)
	clear(a.fileTextures)
	clear(a.simplifiedMeshes)
	a.mu.Unlock()

	a.primMu.Lock()
	a.primCacheGen++
	clear(a.gltfPrimMeshes)
	clear(a.gltfPrimInflight)
	clear(a.gltfPrimMorphMeshes)
	clear(a.gltfPrimMorphInflight)
	clear(a.gltfPrimSkins)
	clear(a.gltfSkinLoss)
	clear(a.gltfSkinBindBounds)
	a.primMu.Unlock()

	if a.materials != nil {
		for _, p := range a.materials.Paths() {
			a.materials.Release(p)
		}
	}
}

// Model loads the glTF model at path, a .gltf or .glb file, on first use and returns the same document after that.
// Concurrent loads of distinct paths run in parallel outside a.mu; concurrent loads of the same path deduplicate via singleflight.
func (a *Assets) Model(path string) (*gltf.Document, error) {
	if err := a.check(path); err != nil {
		return nil, err
	}
	a.mu.Lock()
	if doc, ok := a.models[path]; ok {
		a.mu.Unlock()
		return doc, nil
	}
	if call, ok := a.modelInflight[path]; ok {
		a.mu.Unlock()
		<-call.done
		return call.doc, call.err
	}
	gen := a.cacheGen
	call := &modelLoadCall{done: make(chan struct{})}
	if a.modelInflight == nil {
		a.modelInflight = make(map[string]*modelLoadCall)
	}
	a.modelInflight[path] = call
	maxDecodedBytes := a.maxDecodedBytes
	a.mu.Unlock()

	var (
		doc       *gltf.Document
		err       error
		completed bool
	)
	defer func() {
		a.mu.Lock()
		if a.modelInflight[path] == call {
			delete(a.modelInflight, path)
		}
		if completed && err == nil && a.cacheGen == gen {
			if a.models == nil {
				a.models = make(map[string]*gltf.Document)
			}
			a.models[path] = doc
		}
		a.mu.Unlock()
		call.doc = doc
		if !completed && err == nil {
			call.err = errModelLoadPanicked
		} else {
			call.err = err
		}
		close(call.done)
	}()

	if err = a.lfsContentError(path); err != nil {
		completed = true
		return nil, err
	}
	doc, err = gltf.LoadModelFSWithOptions(a.fsys, path, gltf.LoadOptions{MaxDecodedBytes: maxDecodedBytes, CompactBuffers: true})
	completed = true
	if err != nil {
		return nil, err
	}
	return doc, nil
}

// prewarmModels concurrently loads uncached glTF model paths across up to
// min(GOMAXPROCS, 4) workers so Build overlaps I/O and parsing while bounding
// concurrent parse scratch memory and keeping document-order traversal deterministic.
func (a *Assets) prewarmModels(paths []string) {
	if a == nil || a.fsys == nil || len(paths) < 2 {
		return
	}
	workers := min(len(paths), min(runtime.GOMAXPROCS(0), 4))
	if workers < 2 {
		return
	}
	var pending []string
	a.mu.Lock()
	for _, p := range paths {
		if _, ok := a.models[p]; !ok {
			pending = append(pending, p)
		}
	}
	a.mu.Unlock()
	if len(pending) < 2 {
		return
	}
	workers = min(len(pending), workers)
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1) - 1)
				if i >= len(pending) {
					return
				}
				_, _ = a.Model(pending[i])
			}
		}()
	}
	wg.Wait()
}

// Particles3D loads the particles3d YAML definition at path, loading the surface of a "mesh" emission shape from the model its meshPath names through Model, and the binary vector-field and SDF files it names.
func (a *Assets) Particles3D(path string) (particles.Emitter3DConfig, error) {
	if err := a.check(path); err != nil {
		return particles.Emitter3DConfig{}, err
	}
	data, err := fs.ReadFile(a.fsys, path)
	if err != nil {
		return particles.Emitter3DConfig{}, fmt.Errorf("scenemodel: 3D particles %s: %w", path, err)
	}
	cfg, err := particles.UnmarshalConfig3DYAMLWith(data, particles.Config3DOptions{ResolveMeshSurface: a.ParticleMeshSurface})
	if err != nil {
		return particles.Emitter3DConfig{}, fmt.Errorf("scenemodel: parse 3D particles %s: %w", path, err)
	}
	readAsset := func(name string) ([]byte, error) { return fs.ReadFile(a.fsys, name) }
	if err := particles.ResolvePointCaches3D(&cfg, readAsset); err != nil {
		return particles.Emitter3DConfig{}, fmt.Errorf("scenemodel: 3D particles %s: %w", path, err)
	}
	if err := particles.LoadFieldFiles3D(a.fsys, &cfg); err != nil {
		return particles.Emitter3DConfig{}, fmt.Errorf("scenemodel: 3D particles %s: %w", path, err)
	}
	return cfg, nil
}

// ParticleMeshSurface loads the model at path through Model and returns the world-space triangles of its default scene's drawable nodes as a particle emission surface, for particles.Config3DOptions.ResolveMeshSurface and particles.EffectFiles.MeshSurface3D.
func (a *Assets) ParticleMeshSurface(path string) (*particles.MeshSurface3D, error) {
	doc, err := a.Model(path)
	if err != nil {
		return nil, err
	}
	return particles.NewMeshSurface3D(doc.DrawableTriangles()), nil
}

// Effect loads the versioned particle effect YAML definition at path (*.effect.yaml).
func (a *Assets) Effect(path string) (*particles.Effect, error) {
	if err := a.check(path); err != nil {
		return nil, err
	}
	data, err := fs.ReadFile(a.fsys, path)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: particle effect %s: %w", path, err)
	}
	eff, err := particles.UnmarshalEffectYAML(data)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: parse particle effect %s: %w", path, err)
	}
	return &eff, nil
}

// Scene reads and parses the scene or prefab YAML file at path on first use and returns the same document after that. It lets Assets serve as a sceneformat.SceneResolver for BuildPrefab and sceneformat.Resolve.
func (a *Assets) Scene(path string) (*sceneformat.SceneDoc, error) {
	if err := a.check(path); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if doc, ok := a.scenes[path]; ok {
		return doc, nil
	}
	data, err := fs.ReadFile(a.fsys, path)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: scene %s: %w", path, err)
	}
	doc, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{File: path})
	if err != nil {
		return nil, err
	}
	if a.scenes == nil {
		a.scenes = make(map[string]*sceneformat.SceneDoc)
	}
	a.scenes[path] = doc
	return doc, nil
}

// GridMap loads and parses the YAML grid map at path (*.gridmap.yaml or *.gridmap.yml) on first use and returns the same document after that.
func (a *Assets) GridMap(path string) (*world3d.GridMapDoc, error) {
	if err := a.check(path); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if doc, ok := a.gridMaps[path]; ok {
		return doc, nil
	}
	data, err := fs.ReadFile(a.fsys, path)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: gridMap %s: %w", path, err)
	}
	doc, err := world3d.ParseGridMapWith(data, path)
	if err != nil {
		return nil, err
	}
	if a.gridMaps == nil {
		a.gridMaps = make(map[string]*world3d.GridMapDoc)
	}
	a.gridMaps[path] = doc
	return doc, nil
}

// TerrainAsset loads and validates the YAML terrain at path (*.terrain.yaml or *.terrain.yml)
// via world3d.LoadTerrainFS and render3d.TerrainMaterialFromDoc on first use and returns
// the same TerrainAsset after that.
func (a *Assets) TerrainAsset(path string) (*TerrainAsset, error) {
	if err := a.check(path); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if ta, ok := a.terrains[path]; ok {
		return ta, nil
	}
	hm, doc, err := world3d.LoadTerrainFS(a.fsys, path)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: terrain %s: %w", path, err)
	}
	mat, err := render3d.TerrainMaterialFromDoc(a.fsys, doc)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: terrain %s material: %w", path, err)
	}
	ta := &TerrainAsset{
		Doc:       doc,
		Heightmap: hm,
		Material:  mat,
	}
	if a.terrains == nil {
		a.terrains = make(map[string]*TerrainAsset)
	}
	a.terrains[path] = ta
	return ta, nil
}

// Terrain returns the decoded *world3d.Heightmap for the terrain at path, sharing the same
// instance loaded by TerrainAsset so sceneformat.BuildPhysics heightfield colliders use
// the exact same heightmap as rendered terrain objects. It implements sceneformat.TerrainResolver.
func (a *Assets) Terrain(path string) (*world3d.Heightmap, error) {
	ta, err := a.TerrainAsset(path)
	if err != nil {
		return nil, err
	}
	return ta.Heightmap, nil
}

// Material loads the material file at path through the Assets' resource.Library. It lets Assets serve as a sceneformat.MaterialResolver.
func (a *Assets) Material(path string) (*resource.Material, error) {
	if err := a.check(path); err != nil {
		return nil, err
	}
	return a.materials.Material(path)
}

// PhysicsMaterial loads the *.physics.yaml file at path through the Assets' resource.Library. It lets Assets serve as a sceneformat.PhysicsMaterialResolver for BuildPhysics.
func (a *Assets) PhysicsMaterial(path string) (*resource.PhysicsMaterial, error) {
	if err := a.check(path); err != nil {
		return nil, err
	}
	return a.materials.PhysicsMaterial(path)
}

// Library returns the resource.Library that Material loads from, so a game can reload edited material files into it (resource.Library.Reload).
func (a *Assets) Library() *resource.Library {
	if a == nil {
		return nil
	}
	return a.materials
}

// Image decodes the PNG, JPEG, or WebP image at path on first use and returns the same image after that. An OpenEXR file decodes as a [render3d.FloatImage] (see [render3d.DecodeEXRImage]). KTX2 files return an error directing callers to [Assets.KTX2].
func (a *Assets) Image(path string) (image.Image, error) {
	if err := a.check(path); err != nil {
		return nil, err
	}
	maxDim := a.resolveMaxTexDim("", path)
	imgKey := cachedImageKey{path: path, maxDim: maxDim}
	a.mu.Lock()
	defer a.mu.Unlock()
	if img, ok := a.images[imgKey]; ok {
		return img, nil
	}
	if err := a.lfsContentError(path); err != nil {
		return nil, err
	}
	raw, err := readBoundedFS(a.fsys, path, maxTextureFileBytes)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: image %s: %w", path, err)
	}
	if bytes.HasPrefix(raw, ktx2.Identifier[:]) {
		return nil, fmt.Errorf("scenemodel: image %s: KTX2 texture; load it with KTX2 instead of Image", path)
	}
	img, enc, err := decodeImageBytes(raw)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: image %s: %w", path, err)
	}
	if maxDim > 0 {
		if resized, scaled := downscaleImage(img, maxDim, true); scaled {
			img = resized
			enc = nil
		}
	}
	if a.images == nil {
		a.images = make(map[cachedImageKey]image.Image)
	}
	a.images[imgKey] = img
	if enc != nil {
		if a.encodedImages == nil {
			a.encodedImages = make(map[cachedImageKey]cachedEncodedImage)
		}
		h, ok := textureImageFingerprint(img)
		a.encodedImages[imgKey] = cachedEncodedImage{enc: enc, hash: h, hasHash: ok}
	}
	return img, nil
}

// KTX2 reads and validates the KTX2 texture header and sampling metadata at path on first use and returns the same bytes after that, for [render3d.LoadKTX2].
func (a *Assets) KTX2(path string) ([]byte, error) {
	if err := a.check(path); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if raw, ok := a.ktx2s[path]; ok {
		return raw, nil
	}
	if err := a.lfsContentError(path); err != nil {
		return nil, err
	}
	raw, err := readBoundedFS(a.fsys, path, maxTextureFileBytes)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: ktx2 %s: %w", path, err)
	}
	if err := validateKTX2Container(raw); err != nil {
		return nil, fmt.Errorf("scenemodel: ktx2 %s: %w", path, err)
	}
	if a.ktx2s == nil {
		a.ktx2s = make(map[string][]byte)
	}
	a.ktx2s[path] = raw
	return raw, nil
}

type cachedImageKey struct {
	path   string
	maxDim int
}

type cachedEncodedImage struct {
	enc     *EncodedImage
	hash    uint64
	hasHash bool
}

func cloneEncodedImage(enc *EncodedImage) *EncodedImage {
	if enc == nil {
		return nil
	}
	// Share the immutable encoded payload with capacity capped to length so append cannot alias.
	return &EncodedImage{Bytes: enc.Bytes[:len(enc.Bytes):len(enc.Bytes)], MimeType: enc.MimeType}
}

// textureDataResolver is an internal fast path implemented by *Assets so Build can detect KTX2 textures by magic bytes regardless of file extension and preserve encoded image bytes while keeping ImageResolver and KTX2Resolver simple for custom resolvers.
type textureDataResolver interface {
	loadTextureData(path string, maxDim int) (image.Image, []byte, *EncodedImage, uint64, bool, error)
}

func (a *Assets) loadTextureData(path string, maxDim int) (image.Image, []byte, *EncodedImage, uint64, bool, error) {
	if err := a.check(path); err != nil {
		return nil, nil, nil, 0, false, err
	}
	if maxDim < 0 {
		maxDim = a.resolveMaxTexDim("", path)
	}
	imgKey := cachedImageKey{path: path, maxDim: maxDim}
	a.mu.Lock()
	defer a.mu.Unlock()
	if raw, ok := a.ktx2s[path]; ok {
		return nil, raw, nil, 0, false, nil
	}
	if img, ok := a.images[imgKey]; ok {
		ce := a.encodedImages[imgKey]
		return img, nil, cloneEncodedImage(ce.enc), ce.hash, ce.hasHash, nil
	}
	if err := a.lfsContentError(path); err != nil {
		return nil, nil, nil, 0, false, err
	}
	raw, err := readBoundedFS(a.fsys, path, maxTextureFileBytes)
	if err != nil {
		return nil, nil, nil, 0, false, fmt.Errorf("scenemodel: image %s: %w", path, err)
	}
	if bytes.HasPrefix(raw, ktx2.Identifier[:]) {
		if err := validateKTX2Container(raw); err != nil {
			return nil, nil, nil, 0, false, fmt.Errorf("scenemodel: ktx2 %s: %w", path, err)
		}
		if a.ktx2s == nil {
			a.ktx2s = make(map[string][]byte)
		}
		a.ktx2s[path] = raw
		return nil, raw, nil, 0, false, nil
	}
	img, enc, err := decodeImageBytes(raw)
	if err != nil {
		return nil, nil, nil, 0, false, fmt.Errorf("scenemodel: image %s: %w", path, err)
	}
	if maxDim > 0 {
		if resized, scaled := downscaleImage(img, maxDim, true); scaled {
			img = resized
			enc = nil
		}
	}
	if a.images == nil {
		a.images = make(map[cachedImageKey]image.Image)
	}
	a.images[imgKey] = img
	var ce cachedEncodedImage
	if enc != nil {
		if a.encodedImages == nil {
			a.encodedImages = make(map[cachedImageKey]cachedEncodedImage)
		}
		h, ok := textureImageFingerprint(img)
		ce = cachedEncodedImage{enc: enc, hash: h, hasHash: ok}
		a.encodedImages[imgKey] = ce
	}
	return img, nil, cloneEncodedImage(ce.enc), ce.hash, ce.hasHash, nil
}

// exrMagic is the OpenEXR magic number an EXR file starts with.
var exrMagic = []byte{0x76, 0x2f, 0x31, 0x01}

// bytePeeker implements io.Reader, io.ByteReader, and image's Peek(int) interface
// directly over an immutable byte slice so image.Decode avoids wrapping it in a
// 4 KiB bufio.Reader.
type bytePeeker struct {
	b []byte
	i int
}

func (r *bytePeeker) Read(p []byte) (int, error) {
	if r.i >= len(r.b) {
		return 0, io.EOF
	}
	n := copy(p, r.b[r.i:])
	r.i += n
	return n, nil
}

func (r *bytePeeker) ReadByte() (byte, error) {
	if r.i >= len(r.b) {
		return 0, io.EOF
	}
	c := r.b[r.i]
	r.i++
	return c, nil
}

func (r *bytePeeker) Peek(n int) ([]byte, error) {
	avail := r.b[r.i:]
	if len(avail) < n {
		return avail, io.EOF
	}
	return avail[:n], nil
}

// decodeImageBytes decodes raw as an OpenEXR FloatImage or any format
// registered with package image, returning an EncodedImage when the format is
// one glTF can carry (PNG, JPEG, or WebP).
func decodeImageBytes(raw []byte) (image.Image, *EncodedImage, error) {
	if bytes.HasPrefix(raw, exrMagic) {
		img, err := render3d.DecodeEXRImage(bytes.NewReader(raw))
		return img, nil, err
	}
	r := bytePeeker{b: raw}
	img, format, err := image.Decode(&r)
	if err != nil {
		return nil, nil, err
	}
	if mime := mimeTypeForImageFormat(format); mime != "" {
		return img, &EncodedImage{Bytes: raw, MimeType: mime}, nil
	}
	return img, nil, nil
}

func readBoundedFS(fsys fs.FS, path string, limit int64) ([]byte, error) {
	f, err := fsys.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	initCap := 512
	if info, err := f.Stat(); err == nil && info.Size() > 0 {
		sz := info.Size()
		if sz > limit {
			sz = limit
		}
		if sz+1 <= 64<<20 && int(sz+1) > initCap {
			initCap = int(sz + 1)
		}
	}
	buf := make([]byte, 0, initCap)
	for {
		if len(buf) == cap(buf) {
			nextCap := cap(buf) * 2
			if int64(nextCap) > limit+1 || nextCap <= cap(buf) {
				nextCap = int(limit + 1)
			}
			grown := make([]byte, len(buf), nextCap)
			copy(grown, buf)
			buf = grown
		}
		rem := limit + 1 - int64(len(buf))
		end := cap(buf)
		if int64(end-len(buf)) > rem {
			end = len(buf) + int(rem)
		}
		n, err := f.Read(buf[len(buf):end])
		buf = buf[:len(buf)+n]
		if int64(len(buf)) > limit {
			return nil, fmt.Errorf("exceeds %d byte limit", limit)
		}
		if err == io.EOF {
			return buf, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func validateKTX2Container(raw []byte) error {
	if _, _, err := ktx2.DecodeHeader(raw); err != nil {
		return err
	}
	if _, err := render3d.KTX2Sampler(raw, render3d.SamplerLinearRepeat()); err != nil {
		return err
	}
	return nil
}

// ImportSettings reads and parses the *.import.yaml sidecar beside modelPath on first use and caches the result, returning (nil, nil) when no sidecar file exists.
func (a *Assets) ImportSettings(modelPath string) (*importsettings.File, error) {
	if err := a.check(modelPath); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sidecarLoaded[modelPath] {
		return a.sidecars[modelPath], nil
	}
	sidecarPath := importsettings.Path(modelPath)
	data, err := fs.ReadFile(a.fsys, sidecarPath)
	if errors.Is(err, fs.ErrNotExist) {
		if a.sidecarLoaded == nil {
			a.sidecarLoaded = make(map[string]bool)
		}
		a.sidecarLoaded[modelPath] = true
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scenemodel: sidecar %s: %w", sidecarPath, err)
	}
	f, err := importsettings.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: sidecar %s: %w", sidecarPath, err)
	}
	if a.sidecars == nil {
		a.sidecars = make(map[string]*importsettings.File)
	}
	if a.sidecarLoaded == nil {
		a.sidecarLoaded = make(map[string]bool)
	}
	a.sidecars[modelPath] = f
	a.sidecarLoaded[modelPath] = true
	return f, nil
}

// HDR decodes the Radiance .hdr or OpenEXR .exr panorama at path on first use, telling them apart by content, and returns the same image after that.
func (a *Assets) HDR(path string) (*render3d.HDRImage, error) {
	if err := a.check(path); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if img, ok := a.hdrs[path]; ok {
		return img, nil
	}
	if err := a.lfsContentError(path); err != nil {
		return nil, err
	}
	f, err := a.fsys.Open(path)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: hdr %s: %w", path, err)
	}
	defer f.Close()
	img, err := render3d.DecodeHDR(f)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: hdr %s: %w", path, err)
	}
	if a.hdrs == nil {
		a.hdrs = make(map[string]*render3d.HDRImage)
	}
	a.hdrs[path] = img
	return img, nil
}

// LightProbeGrid parses the baked light probe grid YAML file at path on first use and returns the same grid after that.
func (a *Assets) LightProbeGrid(path string) (*render3d.LightProbeGrid, error) {
	if err := a.check(path); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if g, ok := a.lightProbes[path]; ok {
		return g, nil
	}
	g, err := render3d.LoadLightProbeGridFS(a.fsys, path)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: lightProbeGrid %s: %w", path, err)
	}
	if a.lightProbes == nil {
		a.lightProbes = make(map[string]*render3d.LightProbeGrid)
	}
	a.lightProbes[path] = g
	return g, nil
}

// LUT loads the color lookup table at path (.cube, .3dl, or 2D horizontal strip image) on first use, validates its dimensions, and returns the cached N*N × N RGBA8 strip image.
func (a *Assets) LUT(path string) (*image.NRGBA, error) {
	if err := a.check(path); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if img, ok := a.luts[path]; ok {
		return img, nil
	}
	f, err := a.fsys.Open(path)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: lut %s: %w", path, err)
	}
	defer f.Close()
	var strip *image.NRGBA
	if strings.EqualFold(pathpkg.Ext(path), ".cube") {
		cube, err := render3d.LoadCubeLUT(f)
		if err != nil {
			return nil, fmt.Errorf("scenemodel: lut %s: %w", path, err)
		}
		strip, err = cube.StripImage()
		if err != nil {
			return nil, fmt.Errorf("scenemodel: lut %s: %w", path, err)
		}
	} else if strings.EqualFold(pathpkg.Ext(path), ".3dl") {
		cube, err := render3d.Load3DLLUT(f)
		if err != nil {
			return nil, fmt.Errorf("scenemodel: lut %s: %w", path, err)
		}
		strip, err = cube.StripImage()
		if err != nil {
			return nil, fmt.Errorf("scenemodel: lut %s: %w", path, err)
		}
	} else {
		decoded, _, err := image.Decode(f)
		if err != nil {
			return nil, fmt.Errorf("scenemodel: lut %s: %w", path, err)
		}
		strip, err = lutStripFromImage(decoded)
		if err != nil {
			return nil, fmt.Errorf("scenemodel: lut %s: %w", path, err)
		}
	}
	if a.luts == nil {
		a.luts = make(map[string]*image.NRGBA)
	}
	a.luts[path] = strip
	return strip, nil
}

func lutStripFromImage(img image.Image) (*image.NRGBA, error) {
	if img == nil {
		return nil, fmt.Errorf("%w: nil image", render3d.ErrInvalidLUT)
	}
	b := img.Bounds()
	if _, err := render3d.ValidateLUTStripDimensions(b.Dx(), b.Dy()); err != nil {
		return nil, err
	}
	pb, err := render3d.PixelBufferFromImageRGBA8(img)
	if err != nil {
		return nil, err
	}
	return &image.NRGBA{
		Pix:    pb.Pixels,
		Stride: pb.Stride,
		Rect:   image.Rect(0, 0, pb.Width, pb.Height),
	}, nil
}

// LightmapSidecar parses the baked lightmap sidecar YAML file at path on first use and returns the same document after that.
func (a *Assets) LightmapSidecar(path string) (*render3d.LightmapSidecarDoc, error) {
	if err := a.check(path); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if doc, ok := a.lightmapSidecars[path]; ok {
		return doc, nil
	}
	doc, err := render3d.LoadLightmapSidecarFS(a.fsys, path)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: lightmap sidecar %s: %w", path, err)
	}
	if a.lightmapSidecars == nil {
		a.lightmapSidecars = make(map[string]*render3d.LightmapSidecarDoc)
	}
	a.lightmapSidecars[path] = doc
	return doc, nil
}

// Shader reads the custom shader source file at path (.wgsl or .kage) on first use and returns the same bytes after that.
func (a *Assets) Shader(path string) ([]byte, error) {
	if err := a.check(path); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if b, ok := a.shaders[path]; ok {
		return b, nil
	}
	b, err := readBoundedFS(a.fsys, path, maxShaderFileBytes)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: shader %s: %w", path, err)
	}
	if a.shaders == nil {
		a.shaders = make(map[string][]byte)
	}
	a.shaders[path] = b
	return b, nil
}

// ShaderGraph loads, strictly parses, and validates the *.shadergraph.yaml file at path on first use and returns the same graph after that.
func (a *Assets) ShaderGraph(path string) (*render3d.ShaderGraph, error) {
	if err := a.check(path); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if g, ok := a.shaderGraphs[path]; ok {
		return g, nil
	}
	b, err := readBoundedFS(a.fsys, path, maxShaderFileBytes)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: shaderGraph %s: %w", path, err)
	}
	g, err := render3d.ParseShaderGraph(b)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: shaderGraph %s: %w", path, err)
	}
	if a.shaderGraphs == nil {
		a.shaderGraphs = make(map[string]*render3d.ShaderGraph)
	}
	a.shaderGraphs[path] = g
	return g, nil
}

// Bytes reads the raw bytes of the file at path on first use and returns the same slice after that.
func (a *Assets) Bytes(path string) ([]byte, error) {
	if err := a.check(path); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if b, ok := a.rawBytes[path]; ok {
		return b, nil
	}
	b, err := readBoundedFS(a.fsys, path, maxTextureFileBytes)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: read %s: %w", path, err)
	}
	if a.rawBytes == nil {
		a.rawBytes = make(map[string][]byte)
	}
	a.rawBytes[path] = b
	return b, nil
}

// gltfTexture returns the cached decoded Texture for modelPath's glTF texture ti, decoding once per (modelPath, image, sampler, maxDim) and deduplicating byte-identical embedded images across distinct models by content digest, sampler configuration, and resolved dimension cap. An image in pixels is not decoded again.
func (a *Assets) gltfTexture(modelPath string, doc *gltf.Document, ti int, srgb bool, pixels map[gltfTextureDigestKey]*gltfPixels) (*Texture, error) {
	t, imgIdx, err := gltfTextureImage(doc, ti)
	if err != nil || imgIdx < 0 {
		return nil, err
	}
	a.mu.Lock()
	packed := a.packedImages
	globalMax := a.maxTexDim
	fn := a.maxTexDimFor
	a.mu.Unlock()

	maxDim := globalMax
	if fn != nil {
		if d := fn(modelPath, gltfImageCallbackName(doc.Images[imgIdx])); d > 0 {
			maxDim = d
		}
	}

	key := makeGLTFTextureKey(modelPath, doc, imgIdx, t.Sampler)
	if maxDim > 0 && !packed {
		key.maxDim = maxDim
		key.srgb = srgb
	} else if maxDim > 0 {
		key.maxDim = maxDim
	}

	a.mu.Lock()
	if tex, ok := a.gltfTextures[key]; ok {
		a.mu.Unlock()
		return tex, nil
	}
	gen := a.cacheGen
	a.mu.Unlock()

	prep, err := prepareGLTFTexture(doc, t, imgIdx, packed, maxDim, srgb)
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	if existing, ok := a.gltfTextures[key]; ok {
		a.mu.Unlock()
		return existing, nil
	}
	if existing, ok := a.gltfTexturesByDigest[prep.digestKey]; ok {
		if a.cacheGen == gen {
			if a.gltfTextures == nil {
				a.gltfTextures = make(map[textureKey]*Texture)
			}
			a.gltfTextures[key] = existing
		}
		a.mu.Unlock()
		return existing, nil
	}
	a.mu.Unlock()

	tex, err := finishDecodeGLTFTexture(imgIdx, key, prep, pixels[prep.digestKey])
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	if existing, ok := a.gltfTextures[key]; ok {
		a.mu.Unlock()
		return existing, nil
	}
	if existing, ok := a.gltfTexturesByDigest[prep.digestKey]; ok {
		if a.cacheGen == gen {
			if a.gltfTextures == nil {
				a.gltfTextures = make(map[textureKey]*Texture)
			}
			a.gltfTextures[key] = existing
		}
		a.mu.Unlock()
		return existing, nil
	}
	if a.cacheGen == gen {
		if a.gltfTextures == nil {
			a.gltfTextures = make(map[textureKey]*Texture)
		}
		if a.gltfTexturesByDigest == nil {
			a.gltfTexturesByDigest = make(map[gltfTextureDigestKey]*Texture)
		}
		a.gltfTextures[key] = tex
		a.gltfTexturesByDigest[prep.digestKey] = tex
	}
	a.mu.Unlock()
	return tex, nil
}

// fileTexture returns the cached Texture for a material file's texture with key's sampler setup, calling load for it once across Build, BuildObject and BuildPrefab calls sharing a.
func (a *Assets) fileTexture(key fileTexKey, load func() (*Texture, error)) (*Texture, error) {
	a.mu.Lock()
	if tex, ok := a.fileTextures[key]; ok {
		a.mu.Unlock()
		return tex, nil
	}
	gen := a.cacheGen
	a.mu.Unlock()

	tex, err := load()
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if existing, ok := a.fileTextures[key]; ok {
		return existing, nil
	}
	if a.cacheGen == gen {
		if a.fileTextures == nil {
			a.fileTextures = make(map[fileTexKey]*Texture)
		}
		a.fileTextures[key] = tex
	}
	return tex, nil
}

// simplifiedMesh returns the cached simplified render3d.Mesh for key, running build once per (model, mesh, primitive, uvFrom, weights, ratio, maxError) across Build, BuildObject and BuildPrefab calls sharing a.
func (a *Assets) simplifiedMesh(key meshKey, build func() (render3d.Mesh, error)) (render3d.Mesh, error) {
	a.mu.Lock()
	if m, ok := a.simplifiedMeshes[key]; ok {
		a.simplifyHits++
		a.mu.Unlock()
		return m, nil
	}
	gen := a.cacheGen
	a.mu.Unlock()

	m, err := build()
	if err != nil {
		return render3d.Mesh{}, err
	}

	a.mu.Lock()
	if existing, ok := a.simplifiedMeshes[key]; ok {
		a.simplifyHits++
		a.mu.Unlock()
		return existing, nil
	}
	if a.cacheGen == gen {
		if a.simplifiedMeshes == nil {
			a.simplifiedMeshes = make(map[meshKey]render3d.Mesh)
		}
		a.simplifiedMeshes[key] = m
	}
	a.simplifyMisses++
	a.mu.Unlock()
	return m, nil
}

// simplifiedMeshStats reports the cache hit and miss counts of simplified LOD meshes on a.
func (a *Assets) simplifiedMeshStats() (hits, misses uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.simplifyHits, a.simplifyMisses
}

// gltfPrimMesh returns the immutable cached primitive mesh and tangent presence
// for key across Build, BuildObject, and BuildPrefab calls sharing a.
// Concurrent misses for the same key deduplicate through gltfPrimInflight so
// expensive MikkTSpace tangent generation runs once outside primMu. Returned
// slices are shared read-only across callers.
func (a *Assets) gltfPrimMesh(key gltfPrimMeshKey, compute func(alt cachedGLTFPrimMesh, hasAlt bool) (cachedGLTFPrimMesh, bool, error)) (cachedGLTFPrimMesh, bool, error) {
	a.primMu.RLock()
	if c, ok := a.gltfPrimMeshes[key]; ok {
		a.primMu.RUnlock()
		a.primMeshHits.Add(1)
		return c, true, nil
	}
	a.primMu.RUnlock()

	a.primMu.Lock()
	if c, ok := a.gltfPrimMeshes[key]; ok {
		a.primMu.Unlock()
		a.primMeshHits.Add(1)
		return c, true, nil
	}
	if call, ok := a.gltfPrimInflight[key]; ok {
		a.primMu.Unlock()
		<-call.done
		if call.err != nil {
			return cachedGLTFPrimMesh{}, false, call.err
		}
		a.primMeshHits.Add(1)
		return call.entry, true, nil
	}
	var (
		alt    cachedGLTFPrimMesh
		hasAlt bool
	)
	for _, ak := range altGLTFPrimMeshKeys(key) {
		if c, ok := a.gltfPrimMeshes[ak]; ok {
			alt, hasAlt = c, true
			break
		}
	}
	gen := a.primCacheGen
	call := &primMeshCall{done: make(chan struct{})}
	if a.gltfPrimInflight == nil {
		a.gltfPrimInflight = make(map[gltfPrimMeshKey]*primMeshCall)
	}
	a.gltfPrimInflight[key] = call
	a.primMu.Unlock()

	var (
		entry     cachedGLTFPrimMesh
		genTang   bool
		err       error
		completed bool
	)
	defer func() {
		a.primMu.Lock()
		if a.gltfPrimInflight[key] == call {
			delete(a.gltfPrimInflight, key)
		}
		if completed && err == nil && a.primCacheGen == gen {
			if a.gltfPrimMeshes == nil {
				a.gltfPrimMeshes = make(map[gltfPrimMeshKey]cachedGLTFPrimMesh)
			}
			a.gltfPrimMeshes[key] = entry
		}
		a.primMu.Unlock()
		call.entry = entry
		if !completed && err == nil {
			call.err = errPrimMeshPanicked
		} else {
			call.err = err
		}
		close(call.done)
	}()

	entry, genTang, err = compute(alt, hasAlt)
	completed = true
	if err != nil {
		return cachedGLTFPrimMesh{}, false, err
	}
	a.primMeshMisses.Add(1)
	if genTang {
		a.primTangentGens.Add(1)
	}
	return entry, false, nil
}

// gltfPrimMorphMesh returns the immutable cached zero-weight morph primitive
// template for key across Build, BuildObject, and BuildPrefab calls sharing a.
// Concurrent misses deduplicate through gltfPrimMorphInflight outside primMu.
// Returned mesh, target, and weight slices are shared read-only across zero-weight instances.
func (a *Assets) gltfPrimMorphMesh(key gltfPrimMeshKey, compute func() (cachedGLTFPrimMorphMesh, error)) (cachedGLTFPrimMorphMesh, bool, error) {
	a.primMu.RLock()
	if c, ok := a.gltfPrimMorphMeshes[key]; ok {
		a.primMu.RUnlock()
		a.primMorphHits.Add(1)
		return c, true, nil
	}
	a.primMu.RUnlock()

	a.primMu.Lock()
	if c, ok := a.gltfPrimMorphMeshes[key]; ok {
		a.primMu.Unlock()
		a.primMorphHits.Add(1)
		return c, true, nil
	}
	if call, ok := a.gltfPrimMorphInflight[key]; ok {
		a.primMu.Unlock()
		<-call.done
		if call.err != nil {
			return cachedGLTFPrimMorphMesh{}, false, call.err
		}
		a.primMorphHits.Add(1)
		return call.entry, true, nil
	}
	gen := a.primCacheGen
	call := &primMorphMeshCall{done: make(chan struct{})}
	if a.gltfPrimMorphInflight == nil {
		a.gltfPrimMorphInflight = make(map[gltfPrimMeshKey]*primMorphMeshCall)
	}
	a.gltfPrimMorphInflight[key] = call
	a.primMu.Unlock()

	var (
		entry     cachedGLTFPrimMorphMesh
		err       error
		completed bool
	)
	defer func() {
		a.primMu.Lock()
		if a.gltfPrimMorphInflight[key] == call {
			delete(a.gltfPrimMorphInflight, key)
		}
		if completed && err == nil && a.primCacheGen == gen {
			if a.gltfPrimMorphMeshes == nil {
				a.gltfPrimMorphMeshes = make(map[gltfPrimMeshKey]cachedGLTFPrimMorphMesh)
			}
			a.gltfPrimMorphMeshes[key] = entry
		}
		a.primMu.Unlock()
		call.entry = entry
		if !completed && err == nil {
			call.err = errPrimMeshPanicked
		} else {
			call.err = err
		}
		close(call.done)
	}()

	entry, err = compute()
	completed = true
	if err != nil {
		return cachedGLTFPrimMorphMesh{}, false, err
	}
	a.primMorphMisses.Add(1)
	return entry, false, nil
}

// gltfPrimSkin returns the immutable cached PartSkin for key across builds
// sharing a. Returned slices are shared read-only across callers.
func (a *Assets) gltfPrimSkin(key gltfPrimSkinKey, compute func() (*PartSkin, error)) (*PartSkin, bool, error) {
	a.primMu.RLock()
	if ps, ok := a.gltfPrimSkins[key]; ok {
		a.primMu.RUnlock()
		a.primSkinHits.Add(1)
		return ps, true, nil
	}
	gen := a.primCacheGen
	a.primMu.RUnlock()

	ps, err := compute()
	if err != nil {
		return nil, false, err
	}

	a.primMu.Lock()
	if existing, ok := a.gltfPrimSkins[key]; ok {
		a.primMu.Unlock()
		a.primSkinHits.Add(1)
		return existing, true, nil
	}
	if a.primCacheGen == gen {
		if a.gltfPrimSkins == nil {
			a.gltfPrimSkins = make(map[gltfPrimSkinKey]*PartSkin)
		}
		a.gltfPrimSkins[key] = ps
	}
	a.primMu.Unlock()
	a.primSkinMisses.Add(1)
	return ps, false, nil
}

// gltfPrimSkinLoss returns the cached skin influence loss for key across builds sharing a.
func (a *Assets) gltfPrimSkinLoss(key gltfPrimKey, compute func() render3d.SkinInfluenceLoss) render3d.SkinInfluenceLoss {
	a.primMu.RLock()
	if loss, ok := a.gltfSkinLoss[key]; ok {
		a.primMu.RUnlock()
		a.skinLossHits.Add(1)
		return loss
	}
	gen := a.primCacheGen
	a.primMu.RUnlock()

	loss := compute()

	a.primMu.Lock()
	if existing, ok := a.gltfSkinLoss[key]; ok {
		a.primMu.Unlock()
		a.skinLossHits.Add(1)
		return existing
	}
	if a.primCacheGen == gen {
		if a.gltfSkinLoss == nil {
			a.gltfSkinLoss = make(map[gltfPrimKey]render3d.SkinInfluenceLoss)
		}
		a.gltfSkinLoss[key] = loss
	}
	a.primMu.Unlock()
	a.skinLossMisses.Add(1)
	return loss
}

// skinBindBounds returns the cached bind-pose AABB for key when joints match
// within skinBindBoundsTolerance, computing and caching it outside primMu on miss.
func (a *Assets) skinBindBounds(key skinBindBoundsKey, d *Drawable, joints []math3d.Mat4) math3d.AABB {
	a.primMu.RLock()
	entry, cached := a.gltfSkinBindBounds[key]
	gen := a.primCacheGen
	a.primMu.RUnlock()

	if cached {
		if bounds, ok := entry.reuse(joints); ok {
			a.skinBoundsHits.Add(1)
			return bounds
		}
		return d.skinnedBounds(joints)
	}

	bounds, reach, fastOK := nearIdentityBindBounds(d, joints)
	if !fastOK {
		bounds = d.skinnedBounds(joints)
		reach = skinBindBoundsReach(d)
	}

	a.primMu.Lock()
	if existing, ok := a.gltfSkinBindBounds[key]; ok {
		a.primMu.Unlock()
		if rb, ok := existing.reuse(joints); ok {
			a.skinBoundsHits.Add(1)
			return rb
		}
		return bounds
	}
	if a.primCacheGen == gen {
		if a.gltfSkinBindBounds == nil {
			a.gltfSkinBindBounds = make(map[skinBindBoundsKey]skinBindBoundsEntry)
		}
		a.gltfSkinBindBounds[key] = skinBindBoundsEntry{joints: slices.Clone(joints), bounds: bounds, reach: reach}
	}
	a.primMu.Unlock()
	a.skinBoundsMisses.Add(1)
	return bounds
}

// gltfPrimCacheStats reports the cache hit, miss, and tangent generation counts
// of glTF primitive meshes, skins, skin loss, and bind-pose bounds on a.
func (a *Assets) gltfPrimCacheStats() gltfPrimCacheStats {
	return gltfPrimCacheStats{
		MeshHits:         a.primMeshHits.Load(),
		MeshMisses:       a.primMeshMisses.Load(),
		TangentGens:      a.primTangentGens.Load(),
		SkinHits:         a.primSkinHits.Load(),
		SkinMisses:       a.primSkinMisses.Load(),
		SkinLossHits:     a.skinLossHits.Load(),
		SkinLossMisses:   a.skinLossMisses.Load(),
		SkinBoundsHits:   a.skinBoundsHits.Load(),
		SkinBoundsMisses: a.skinBoundsMisses.Load(),
	}
}

// check returns why a cannot read path, or nil.
func (a *Assets) check(path string) error {
	switch {
	case a == nil || a.fsys == nil:
		return fmt.Errorf("scenemodel: no file system to load %q from", path)
	case !fs.ValidPath(path) || path == ".":
		return fmt.Errorf("scenemodel: %q is not a slash-separated path relative to the project root", path)
	}
	return nil
}

var lfsPrefixPool = sync.Pool{
	New: func() any {
		return new([lfs.PointerPrefixSize]byte)
	},
}

// lfsContentError returns the error for a Git LFS pointer at path whose content was not fetched, a *loaderr.Error whose File is path, and nil for any other file: only a prefix is read, so the whole media file never enters memory. Callers return it as it is, since it already names the file.
func (a *Assets) lfsContentError(path string) error {
	f, err := a.fsys.Open(path)
	if err != nil {
		// The load that follows reports a file that cannot be read in its own terms.
		return nil
	}
	defer f.Close()
	bufp := lfsPrefixPool.Get().(*[lfs.PointerPrefixSize]byte)
	defer lfsPrefixPool.Put(bufp)
	n, err := io.ReadFull(f, bufp[:])
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil
	}
	return lfs.ContentErrorFile(path, bufp[:n])
}
