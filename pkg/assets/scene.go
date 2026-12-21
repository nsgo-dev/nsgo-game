package assets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/lfs"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

type sceneSpecData struct {
	scenes   sceneformat.SceneResolver
	depKind  string
	depPath  string
	sceneURI string
}

type sceneAtlasPaths struct {
	jsonPath string
	imgPath  string
}

type scenePlan struct {
	specName  string
	sceneURI  string
	scenes    sceneformat.SceneResolver
	resolved  *sceneformat.SceneDoc
	depSpecs  []string
	subScenes []string
	deps      []sceneformat.Dependency
	// chunkDirs are the chunk directories of the scene's streamed tilemaps (sceneformat.DependencyChunks), whose files Build and the built scene read as they stream rather than at load.
	chunkDirs []string
}

// streamsFile reports whether p is a file in one of the plan's chunk directories.
func (p *scenePlan) streamsFile(file string) bool {
	for _, dir := range p.chunkDirs {
		if strings.HasPrefix(file, dir+"/") {
			return true
		}
	}
	return false
}

type groupSceneState struct {
	g         *Group
	scenes    map[string]*sceneformat.BuiltScene
	plans     map[string]*scenePlan
	files     map[string][]byte
	materials map[string]*resource.Material
	particles map[string]particles.Config
	skeletons map[string]*skeletal.SkeletonData
	atlasMeta map[string]sceneAtlasPaths
}

func (g *Group) ensureSceneState() *groupSceneState {
	if st, ok := g.scene.(*groupSceneState); ok && st != nil {
		return st
	}
	st := &groupSceneState{g: g}
	g.scene = st
	return st
}

// AddScene registers a YAML scene file to be parsed, resolved, and built as part
// of the group.
//
// During Load, the scene file and any scenes it instances or inherits are read and resolved off the engine goroutine, every resource the scene depends on (atlases, images, tilemaps, tilesets, materials, 2D and 3D particle emitters, particle effects and the emitter files they name, models, sounds, and skeletal rigs) is added to the group so progress counts it and loaded off the engine goroutine, and sceneformat.Build runs on the engine goroutine once all dependencies are ready without reading any file synchronously.
//
// scenes may be nil to read scene files through the group's file system or
// Manager.ReadAsset; when non-nil it resolves instanced and inherited scenes
// (and, if it also implements sceneformat.FileResolver, AssetResolver,
// MaterialResolver, or LDtkOptionsResolver, supplies fallback lookups for them).
func (g *Group) AddScene(name, path string, scenes sceneformat.SceneResolver) *Group {
	g.ensureSceneState()
	return g.addSpec(assetSpec{
		name:      name,
		kind:      kindScene,
		uri:       path,
		sceneData: sceneSpecData{scenes: scenes},
	})
}

// Scene returns the built scene named name, if present in the group.
func (g *Group) Scene(name string) (*sceneformat.BuiltScene, bool) {
	st, ok := g.scene.(*groupSceneState)
	if !ok || st == nil {
		return nil, false
	}
	sc, found := st.scenes[name]
	return sc, found
}

func (s *groupSceneState) get(name string) (any, bool) {
	sc, ok := s.scenes[name]
	return sc, ok
}

func (s *groupSceneState) sceneLoaded(name string) bool {
	sc, ok := s.scenes[name]
	return ok && sc != nil
}

func (s *groupSceneState) resetOnLoad(retrying bool) {
	if !retrying {
		s.scenes = map[string]*sceneformat.BuiltScene{}
		s.plans = map[string]*scenePlan{}
		s.files = map[string][]byte{}
		s.materials = map[string]*resource.Material{}
		s.particles = map[string]particles.Config{}
		s.skeletons = map[string]*skeletal.SkeletonData{}
		s.atlasMeta = map[string]sceneAtlasPaths{}
		return
	}
	if s.scenes == nil {
		s.scenes = map[string]*sceneformat.BuiltScene{}
	}
	if s.plans == nil {
		s.plans = map[string]*scenePlan{}
	}
	if s.files == nil {
		s.files = map[string][]byte{}
	}
	if s.materials == nil {
		s.materials = map[string]*resource.Material{}
	}
	if s.particles == nil {
		s.particles = map[string]particles.Config{}
	}
	if s.skeletons == nil {
		s.skeletons = map[string]*skeletal.SkeletonData{}
	}
	if s.atlasMeta == nil {
		s.atlasMeta = map[string]sceneAtlasPaths{}
	}
}

func (s *groupSceneState) releaseSpec(name string) {
	delete(s.scenes, name)
	delete(s.plans, name)
}

func (s *groupSceneState) releaseAll() {
	s.scenes = nil
	s.plans = nil
	s.files = nil
	s.materials = nil
	s.particles = nil
	s.skeletons = nil
	s.atlasMeta = nil
}

func (s *groupSceneState) onItemComplete(gen uint64) {
	s.tryBuildReadyScenes(gen)
}

func sceneRelPath(uri string) string {
	rel := strings.TrimPrefix(uri, "asset:")
	return strings.TrimPrefix(rel, "/")
}

func sceneAssetURI(baseURI, relPath string) string {
	if strings.HasPrefix(relPath, "asset:") {
		return relPath
	}
	clean := strings.TrimPrefix(relPath, "/")
	if strings.HasPrefix(baseURI, "asset:") {
		return "asset:" + clean
	}
	return clean
}

func depSpecName(kind, depPath string) string {
	return "scene_dep:" + kind + ":" + depPath
}

type sceneReadCaps struct {
	hasReadAsset   bool
	hasGroupReader bool
}

func (g *Group) captureSceneReadCaps() sceneReadCaps {
	hasReadAsset := g.m.ReadAsset != nil
	return sceneReadCaps{
		hasReadAsset:   hasReadAsset,
		hasGroupReader: g.fs != nil || g.m.fs != nil || hasReadAsset || g.m.remote != nil,
	}
}

func (g *Group) readSceneFile(
	ctx context.Context,
	gen uint64,
	readFn func(context.Context, string) ([]byte, error),
	caps sceneReadCaps,
	specName string,
	baseURI string,
	relPath string,
	scenes sceneformat.SceneResolver,
) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	uri := sceneAssetURI(baseURI, relPath)
	fr, hasFR := scenes.(sceneformat.FileResolver)

	if caps.hasGroupReader {
		data, err := g.readSpecBytes(ctx, gen, readFn, specName, uri, 0)
		if err == nil {
			return data, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, fs.ErrNotExist) && hasFR {
			if fdata, ferr := fr.ReadFile(relPath); ferr == nil {
				return fdata, nil
			}
		}
		return nil, err
	}
	if hasFR {
		return fr.ReadFile(relPath)
	}
	return g.readSpecBytes(ctx, gen, readFn, specName, uri, 0)
}

// sceneWorkerResolver runs off the engine goroutine to parse, resolve, and
// collect dependencies of a scene file while respecting context cancellation.
type sceneWorkerResolver struct {
	g        *Group
	gen      uint64
	ctx      context.Context
	readFn   func(context.Context, string) ([]byte, error)
	caps     sceneReadCaps
	specName string
	baseURI  string
	scenes   sceneformat.SceneResolver

	mu        sync.Mutex
	docCache  map[string]*sceneformat.SceneDoc
	fileCache map[string][]byte
	rawBytes  int64
}

func (r *sceneWorkerResolver) Scene(p string) (*sceneformat.SceneDoc, error) {
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	if doc, ok := r.docCache[p]; ok {
		r.mu.Unlock()
		return doc, nil
	}
	r.mu.Unlock()

	var (
		doc *sceneformat.SceneDoc
		err error
	)
	if r.caps.hasReadAsset {
		var data []byte
		data, err = r.g.readSceneFile(r.ctx, r.gen, r.readFn, r.caps, r.specName, r.baseURI, p, r.scenes)
		if err == nil {
			r.mu.Lock()
			r.rawBytes += int64(len(data))
			r.mu.Unlock()
			doc, err = sceneformat.Parse(data)
			if err != nil {
				err = loaderr.WithFile(err, p)
			}
		} else if errors.Is(err, fs.ErrNotExist) && r.scenes != nil && r.ctx.Err() == nil {
			doc, err = r.scenes.Scene(p)
		}
	} else if r.scenes != nil {
		doc, err = r.scenes.Scene(p)
	} else {
		var data []byte
		data, err = r.g.readSceneFile(r.ctx, r.gen, r.readFn, r.caps, r.specName, r.baseURI, p, nil)
		if err == nil {
			r.mu.Lock()
			r.rawBytes += int64(len(data))
			r.mu.Unlock()
			doc, err = sceneformat.Parse(data)
			if err != nil {
				err = loaderr.WithFile(err, p)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.docCache[p] = doc
	r.mu.Unlock()
	return doc, nil
}

func (r *sceneWorkerResolver) ReadFile(p string) ([]byte, error) {
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	if data, ok := r.fileCache[p]; ok {
		r.mu.Unlock()
		return data, nil
	}
	r.mu.Unlock()

	data, err := r.g.readSceneFile(r.ctx, r.gen, r.readFn, r.caps, r.specName, r.baseURI, p, r.scenes)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.fileCache[p] = data
	r.mu.Unlock()
	return data, nil
}

func (s *groupSceneState) startScene(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), ratio, atlasScale float32, spec assetSpec) {
	g := s.g
	if plan, ok := s.plans[spec.name]; ok && plan.resolved != nil {
		// Retry after a partial dependency failure: dependencies are already registered
		// and started by startSpecs; build immediately if every dependency is now loaded.
		s.tryBuildReadyScenes(gen)
		return
	}

	sd, _ := spec.sceneData.(sceneSpecData)
	caps := g.captureSceneReadCaps()

	go func() {
		wr := &sceneWorkerResolver{
			g:         g,
			gen:       gen,
			ctx:       loadCtx,
			readFn:    readFn,
			caps:      caps,
			specName:  spec.name,
			baseURI:   spec.uri,
			scenes:    sd.scenes,
			docCache:  make(map[string]*sceneformat.SceneDoc),
			fileCache: make(map[string][]byte),
		}
		rel := sceneRelPath(spec.uri)
		rawDoc, err := wr.Scene(rel)
		var (
			resolved *sceneformat.SceneDoc
			deps     []sceneformat.Dependency
		)
		if err == nil {
			resolved, err = sceneformat.Resolve(rawDoc, wr)
		}
		if err == nil {
			deps, err = sceneformat.Dependencies(rawDoc, wr)
		}
		if err == nil && loadCtx.Err() != nil {
			err = loadCtx.Err()
		}
		rawLen := wr.rawBytes

		g.m.postWithCleanup(nil, func() {
			if !g.isActive(gen) {
				return
			}
			if err != nil {
				g.failLoad(gen, fmt.Errorf("assets: scene %q: %w", spec.name, err))
				return
			}
			g.rawBytes[spec.name] = rawLen
			plan := &scenePlan{
				specName: spec.name,
				sceneURI: spec.uri,
				scenes:   sd.scenes,
				resolved: resolved,
			}

			var newSpecs []assetSpec
			for _, dep := range deps {
				if dep.Kind == sceneformat.DependencyScene {
					plan.subScenes = append(plan.subScenes, dep.Path)
					continue
				}
				if dep.Kind == sceneformat.DependencyChunks {
					plan.chunkDirs = append(plan.chunkDirs, dep.Path)
					continue
				}
				plan.deps = append(plan.deps, dep)
				if depName, alreadyDone, existing := g.bindExistingSceneDep(dep); existing {
					if !alreadyDone && depName != "" {
						plan.depSpecs = append(plan.depSpecs, depName)
					}
					continue
				}
				depName := depSpecName(dep.Kind, dep.Path)
				plan.depSpecs = append(plan.depSpecs, depName)
				if _, exists := g.index[depName]; !exists {
					depSpec := assetSpec{
						name:      depName,
						kind:      kindSceneDep,
						uri:       sceneAssetURI(spec.uri, dep.Path),
						generated: true,
						sceneData: sceneSpecData{
							scenes:   sd.scenes,
							depKind:  dep.Kind,
							depPath:  dep.Path,
							sceneURI: spec.uri,
						},
					}
					g.index[depName] = len(g.specs)
					g.specs = append(g.specs, depSpec)
					newSpecs = append(newSpecs, depSpec)
				}
			}

			s.plans[spec.name] = plan

			if len(newSpecs) > 0 {
				g.prepareWeights(ratio, atlasScale)
				bytesLoaded, progress := g.computeProgress(true)
				g.bytesLoaded = bytesLoaded
				g.m.cx.Batch(func() {
					g.totalSig.Set(len(g.specs))
					g.bytesTotalSig.Set(g.bytesTotal)
					g.bytesLoadedSig.Set(bytesLoaded)
					g.progressSig.Set(progress)
				})
				for _, ds := range newSpecs {
					if !g.isActive(gen) {
						return
					}
					g.startSpec(gen, loadCtx, readFn, ratio, atlasScale, ds)
				}
			}

			s.tryBuildReadyScenes(gen)
		})
	}()
}

// bindExistingSceneDep checks whether an explicit spec on g or an already-loaded
// asset on g.m already supplies dep.
func (g *Group) bindExistingSceneDep(dep sceneformat.Dependency) (specName string, alreadyDone bool, existing bool) {
	switch dep.Kind {
	case sceneformat.DependencyAtlas:
		if idx, ok := g.index[dep.Path]; ok && !g.specs[idx].generated && g.specs[idx].kind == kindAtlas {
			return dep.Path, g.loadedSpecs[dep.Path], true
		}
		if _, ok := g.m.Atlas(dep.Path); ok {
			return "", true, true
		}
	case sceneformat.DependencySound:
		if idx, ok := g.index[dep.Path]; ok && !g.specs[idx].generated && g.specs[idx].kind == kindSound {
			return dep.Path, g.loadedSpecs[dep.Path], true
		}
		if _, ok := g.m.Sound(dep.Path); ok {
			return "", true, true
		}
	case sceneformat.DependencyImage:
		if idx, ok := g.index[dep.Path]; ok && !g.specs[idx].generated && g.specs[idx].kind == kindImage {
			return dep.Path, g.loadedSpecs[dep.Path], true
		}
		if _, ok := g.m.Image(dep.Path); ok {
			return "", true, true
		}
	}
	return "", false, false
}

func (s *groupSceneState) startSceneDep(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), atlasScale float32, spec assetSpec) {
	sd, _ := spec.sceneData.(sceneSpecData)
	caps := s.g.captureSceneReadCaps()
	switch sd.depKind {
	case sceneformat.DependencyAtlas:
		s.startSceneAtlasDep(gen, loadCtx, readFn, caps, atlasScale, spec, sd)
	case sceneformat.DependencySound:
		s.startSceneSoundDep(gen, loadCtx, readFn, caps, spec, sd)
	case sceneformat.DependencyImage:
		s.startSceneImageDep(gen, loadCtx, readFn, caps, spec, sd)
	case sceneformat.DependencyMaterial:
		s.startSceneMaterialDep(gen, loadCtx, readFn, caps, spec, sd)
	case sceneformat.DependencyParticles:
		s.startSceneParticlesDep(gen, loadCtx, readFn, caps, spec, sd)
	case sceneformat.DependencySkeleton:
		s.startSceneSkeletonDep(gen, loadCtx, readFn, caps, spec, sd)
	default:
		// tilemap, tileset, model, particles3d, effect: load raw bytes off-thread and cache in files/bytes, which memSceneResolver.ReadFile serves to Build.
		s.startSceneFileDep(gen, loadCtx, readFn, caps, spec, sd)
	}
}

func (s *groupSceneState) startSceneAtlasDep(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), caps sceneReadCaps, atlasScale float32, spec assetSpec, sd sceneSpecData) {
	g := s.g
	go func() {
		atlas, rawLen, paths, err := s.loadSceneAtlasDep(loadCtx, gen, readFn, caps, atlasScale, spec, sd)
		g.m.postWithCleanup(nil, func() {
			if !g.isActive(gen) {
				return
			}
			if err != nil {
				g.failLoad(gen, fmt.Errorf("assets: atlas %q: %w", sd.depPath, err))
				return
			}
			g.atlases[sd.depPath] = atlas
			if s.atlasMeta == nil {
				s.atlasMeta = map[string]sceneAtlasPaths{}
			}
			s.atlasMeta[sd.depPath] = paths
			g.rawBytes[spec.name] = rawLen
			g.m.trackAtlasMemory(g, assetSpec{name: sd.depPath})
			g.completeItem(gen, spec.name)
		})
	}()
}

func (s *groupSceneState) loadSceneAtlasDep(ctx context.Context, gen uint64, readFn func(context.Context, string) ([]byte, error), caps sceneReadCaps, atlasScale float32, spec assetSpec, sd sceneSpecData) (*sprite.Atlas, int64, sceneAtlasPaths, error) {
	g := s.g
	readFile := func(rel string) ([]byte, error) {
		return g.readSceneFile(ctx, gen, readFn, caps, spec.name, sd.sceneURI, rel, sd.scenes)
	}
	return loadSceneAtlasDepWithRead(ctx, readFile, caps, atlasScale, sd.sceneURI, sd.depPath, sd.scenes)
}

func loadSceneAtlasDepWithRead(
	ctx context.Context,
	readFile func(relPath string) ([]byte, error),
	caps sceneReadCaps,
	atlasScale float32,
	sceneURI string,
	depPath string,
	scenes sceneformat.SceneResolver,
) (*sprite.Atlas, int64, sceneAtlasPaths, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, sceneAtlasPaths{}, err
	}
	if ar, ok := scenes.(sceneformat.AssetResolver); ok && !caps.hasReadAsset && !caps.hasGroupReader {
		if a, err := ar.Atlas(depPath); err == nil && a != nil {
			return a, 0, sceneAtlasPaths{}, nil
		}
	}

	jsonPath := depPath
	if !strings.HasSuffix(strings.ToLower(jsonPath), ".json") {
		jsonPath += ".json"
	}
	chosenPath := jsonPath
	var (
		data []byte
		err  error
	)
	if validReducedAtlasScale(atlasScale) {
		if variantPath := scaleAtlasURI(jsonPath, atlasScale); variantPath != jsonPath {
			chosenPath = variantPath
			data, err = readFile(variantPath)
			if err != nil && ctx.Err() == nil && isNotFoundError(err) {
				chosenPath = jsonPath
				data, err = readFile(jsonPath)
			}
		} else {
			data, err = readFile(jsonPath)
		}
	} else {
		data, err = readFile(jsonPath)
	}
	jsonPath = chosenPath
	if err != nil {
		if ar, ok := scenes.(sceneformat.AssetResolver); ok && ctx.Err() == nil {
			if a, aerr := ar.Atlas(depPath); aerr == nil && a != nil {
				return a, 0, sceneAtlasPaths{}, nil
			}
		}
		return nil, 0, sceneAtlasPaths{}, fmt.Errorf("read %q: %w", jsonPath, err)
	}

	var meta struct {
		Meta struct {
			Image string `json:"image"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, 0, sceneAtlasPaths{}, loaderr.WithFile(err, jsonPath)
	}

	var (
		img     core.ImageSource
		imgLen  int64
		imgPath string
	)
	if ref := meta.Meta.Image; ref != "" {
		if strings.ContainsRune(ref, '\\') || path.IsAbs(ref) {
			return nil, 0, sceneAtlasPaths{}, fmt.Errorf("%s: invalid meta.image %q", jsonPath, ref)
		}
		imgPath = path.Join(path.Dir(jsonPath), ref)
		if !fs.ValidPath(imgPath) {
			return nil, 0, sceneAtlasPaths{}, fmt.Errorf("%s: meta.image %q leads outside project root", jsonPath, ref)
		}
		imgData, err := readFile(imgPath)
		if err != nil {
			return nil, 0, sceneAtlasPaths{}, fmt.Errorf("%s: meta.image %q: %w", jsonPath, imgPath, err)
		}
		// The page is kept as bytes and decoded only when drawn, so an unfetched Git LFS pointer has to be caught here.
		if lfsErr := lfs.ContentErrorFile(imgPath, imgData); lfsErr != nil {
			return nil, 0, sceneAtlasPaths{}, fmt.Errorf("%s: meta.image: %w", jsonPath, lfsErr)
		}
		img = core.ImageSource{
			URI:  sceneAssetURI(sceneURI, imgPath),
			Data: imgData,
		}
		imgLen = int64(len(imgData))
	}

	atlas, err := sprite.LoadAtlas(img, data)
	if err != nil {
		return nil, 0, sceneAtlasPaths{}, loaderr.WithFile(err, jsonPath)
	}
	return atlas, int64(len(data)) + imgLen, sceneAtlasPaths{jsonPath: jsonPath, imgPath: imgPath}, nil
}

func (s *groupSceneState) startSceneSoundDep(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), caps sceneReadCaps, spec assetSpec, sd sceneSpecData) {
	g := s.g
	go func() {
		data, err := g.readSceneFile(loadCtx, gen, readFn, caps, spec.name, sd.sceneURI, sd.depPath, sd.scenes)
		g.m.postWithCleanup(nil, func() {
			if !g.isActive(gen) {
				return
			}
			if err != nil {
				g.failLoad(gen, fmt.Errorf("assets: sound %q: read %q: %w", sd.depPath, sd.depPath, err))
				return
			}
			g.m.cx.Run(func() {
				audio.LoadSound(g.m.cx, audio.Source{Data: data}, func(snd *audio.Sound, lerr error) {
					if !g.isActive(gen) {
						if snd != nil {
							snd.Close()
						}
						return
					}
					if lerr != nil {
						if snd != nil {
							snd.Close()
						}
						// The scene names the sound by its path, which the unfetched-pointer error already starts with.
						if lfsErr := lfs.ContentErrorFile(sd.depPath, data); lfsErr != nil {
							g.failLoad(gen, lfsErr)
							return
						}
						g.failLoad(gen, fmt.Errorf("assets: sound %q: %w", sd.depPath, lerr))
						return
					}
					g.sounds[sd.depPath] = snd
					g.rawBytes[spec.name] = int64(len(data))
					g.m.trackSoundMemory(g, assetSpec{name: sd.depPath})
					g.completeItem(gen, spec.name)
				})
			})
		})
	}()
}

func (s *groupSceneState) startSceneImageDep(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), caps sceneReadCaps, spec assetSpec, sd sceneSpecData) {
	g := s.g
	go func() {
		data, err := g.readSceneFile(loadCtx, gen, readFn, caps, spec.name, sd.sceneURI, sd.depPath, sd.scenes)
		// The image is kept as bytes and decoded only when drawn, so an unfetched Git LFS pointer has to be caught here; the error already starts with the path the scene names it by.
		var lfsErr error
		if err == nil {
			lfsErr = lfs.ContentErrorFile(sd.depPath, data)
		}
		g.m.postWithCleanup(nil, func() {
			if !g.isActive(gen) {
				return
			}
			if err != nil {
				g.failLoad(gen, fmt.Errorf("assets: image %q: %w", sd.depPath, err))
				return
			}
			if lfsErr != nil {
				g.failLoad(gen, lfsErr)
				return
			}
			g.images[sd.depPath] = core.ImageSource{URI: spec.uri, Data: data}
			g.rawBytes[spec.name] = int64(len(data))
			g.m.trackImageMemory(g, assetSpec{name: sd.depPath}, core.Size{})
			g.completeItem(gen, spec.name)
		})
	}()
}

func (s *groupSceneState) startSceneMaterialDep(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), caps sceneReadCaps, spec assetSpec, sd sceneSpecData) {
	g := s.g
	go func() {
		var (
			mat    *resource.Material
			rawLen int64
			err    error
		)
		data, rerr := g.readSceneFile(loadCtx, gen, readFn, caps, spec.name, sd.sceneURI, sd.depPath, sd.scenes)
		if rerr == nil {
			rawLen = int64(len(data))
			mat, err = resource.ParseAs[*resource.Material](data)
			if err != nil {
				err = loaderr.WithFile(err, sd.depPath)
			}
		} else if mr, ok := sd.scenes.(sceneformat.MaterialResolver); ok && loadCtx.Err() == nil && errors.Is(rerr, fs.ErrNotExist) {
			mat, err = mr.Material(sd.depPath)
		} else {
			err = rerr
		}
		g.m.postWithCleanup(nil, func() {
			if !g.isActive(gen) {
				return
			}
			if err != nil {
				g.failLoad(gen, fmt.Errorf("assets: material %q: %w", sd.depPath, err))
				return
			}
			s.materials[sd.depPath] = mat
			g.rawBytes[spec.name] = rawLen
			g.completeItem(gen, spec.name)
		})
	}()
}

func (s *groupSceneState) startSceneParticlesDep(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), caps sceneReadCaps, spec assetSpec, sd sceneSpecData) {
	g := s.g
	go func() {
		var (
			cfg    particles.Config
			rawLen int64
			err    error
		)
		data, rerr := g.readSceneFile(loadCtx, gen, readFn, caps, spec.name, sd.sceneURI, sd.depPath, sd.scenes)
		if rerr == nil {
			rawLen = int64(len(data))
			cfg, err = particles.UnmarshalConfigYAML(data)
			if err != nil {
				err = loaderr.WithFile(err, sd.depPath)
			}
		} else if pr, ok := sd.scenes.(sceneformat.ParticlesResolver); ok && loadCtx.Err() == nil && errors.Is(rerr, fs.ErrNotExist) {
			cfg, err = pr.Particles(sd.depPath)
		} else {
			err = rerr
		}
		g.m.postWithCleanup(nil, func() {
			if !g.isActive(gen) {
				return
			}
			if err != nil {
				g.failLoad(gen, fmt.Errorf("assets: particles %q: %w", sd.depPath, err))
				return
			}
			s.particles[sd.depPath] = cfg
			g.rawBytes[spec.name] = rawLen
			g.completeItem(gen, spec.name)
		})
	}()
}

func (s *groupSceneState) startSceneSkeletonDep(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), caps sceneReadCaps, spec assetSpec, sd sceneSpecData) {
	g := s.g
	go func() {
		var (
			skel   *skeletal.SkeletonData
			rawLen int64
			err    error
		)
		data, rerr := g.readSceneFile(loadCtx, gen, readFn, caps, spec.name, sd.sceneURI, sd.depPath, sd.scenes)
		if rerr == nil {
			rawLen = int64(len(data))
			skel, err = skeletal.Load(data)
			if err != nil {
				err = loaderr.WithFile(err, sd.depPath)
			}
		} else if sr, ok := sd.scenes.(sceneformat.SkeletonResolver); ok && loadCtx.Err() == nil && errors.Is(rerr, fs.ErrNotExist) {
			skel, err = sr.Skeleton(sd.depPath)
		} else {
			err = rerr
		}
		g.m.postWithCleanup(nil, func() {
			if !g.isActive(gen) {
				return
			}
			if err != nil {
				g.failLoad(gen, fmt.Errorf("assets: skeleton %q: %w", sd.depPath, err))
				return
			}
			s.skeletons[sd.depPath] = skel
			g.rawBytes[spec.name] = rawLen
			g.completeItem(gen, spec.name)
		})
	}()
}

func (s *groupSceneState) startSceneFileDep(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), caps sceneReadCaps, spec assetSpec, sd sceneSpecData) {
	g := s.g
	go func() {
		data, err := g.readSceneFile(loadCtx, gen, readFn, caps, spec.name, sd.sceneURI, sd.depPath, sd.scenes)
		if err == nil && sd.depKind == sceneformat.DependencyTileset &&
			(strings.HasSuffix(strings.ToLower(sd.depPath), ".yaml") || strings.HasSuffix(strings.ToLower(sd.depPath), ".yml")) {
			if _, perr := tilemap.ParseTileset(data); perr != nil {
				err = loaderr.WithFile(perr, sd.depPath)
			}
		}
		g.m.postWithCleanup(nil, func() {
			if !g.isActive(gen) {
				return
			}
			if err != nil {
				g.failLoad(gen, fmt.Errorf("assets: %s %q: %w", sd.depKind, sd.depPath, err))
				return
			}
			s.files[sd.depPath] = data
			if idx, ok := g.index[sd.depPath]; !ok || g.specs[idx].generated {
				g.bytes[sd.depPath] = data
				g.m.trackBytesMemory(g, assetSpec{name: sd.depPath})
			}
			g.rawBytes[spec.name] = int64(len(data))
			g.completeItem(gen, spec.name)
		})
	}()
}

func (s *groupSceneState) tryBuildReadyScenes(gen uint64) {
	g := s.g
	if !g.isActive(gen) || len(s.plans) == 0 {
		return
	}
	for _, spec := range g.specs {
		if !g.isActive(gen) {
			return
		}
		if spec.kind != kindScene || g.loadedSpecs[spec.name] {
			continue
		}
		plan, ok := s.plans[spec.name]
		if !ok || plan.resolved == nil {
			continue
		}
		ready := true
		for _, depName := range plan.depSpecs {
			if !g.loadedSpecs[depName] {
				ready = false
				break
			}
		}
		if !ready {
			continue
		}
		built, err := sceneformat.Build(plan.resolved, &memSceneResolver{s: s, plan: plan})
		if err != nil {
			g.failLoad(gen, fmt.Errorf("assets: scene %q: %w", spec.name, err))
			return
		}
		s.scenes[spec.name] = built
		g.completeItem(gen, spec.name)
	}
}

// memSceneResolver serves sceneformat.Build purely from assets already loaded
// into memory on the Group (or Manager), so Build never performs synchronous
// file I/O on the engine goroutine.
type memSceneResolver struct {
	s    *groupSceneState
	plan *scenePlan
}

func (r *memSceneResolver) Atlas(name string) (*sprite.Atlas, error) {
	if a, ok := r.s.g.atlases[name]; ok && a != nil {
		return a, nil
	}
	if a, ok := r.s.g.m.Atlas(name); ok && a != nil {
		return a, nil
	}
	return nil, fmt.Errorf("atlas %q not preloaded", name)
}

func (r *memSceneResolver) ReadFile(p string) ([]byte, error) {
	if data, ok := r.s.files[p]; ok {
		return data, nil
	}
	if data, ok := r.s.g.bytes[p]; ok {
		return data, nil
	}
	if r.plan != nil && r.plan.streamsFile(p) {
		return r.s.g.readStreamedFile(p)
	}
	return nil, fmt.Errorf("file %q not preloaded", p)
}

// readStreamedFile reads p, a chunk file a scene's streamed tilemap reads as it runs (sceneformat.DependencyChunks), from the group's file system, or else the manager's (WithFS). Streaming reads it synchronously on the engine goroutine, where the app's resources, which arrive on that goroutine, cannot be read, so it needs one of them. A file neither holds is fs.ErrNotExist, an empty chunk.
func (g *Group) readStreamedFile(p string) ([]byte, error) {
	var err error
	for _, fsys := range [...]fs.FS{g.fs, g.m.fs} {
		if fsys == nil {
			continue
		}
		var data []byte
		if data, err = fs.ReadFile(fsys, p); !errors.Is(err, fs.ErrNotExist) {
			return data, err
		}
	}
	if err == nil {
		return nil, fmt.Errorf("streaming chunk file %q needs a file system to read it from: mount one with Group.SetFS or WithFS", p)
	}
	return nil, err
}

func (r *memSceneResolver) Image(p string) (core.ImageSource, error) {
	if img, ok := r.s.g.images[p]; ok {
		return img, nil
	}
	if img, ok := r.s.g.m.Image(p); ok {
		return img, nil
	}
	return core.ImageSource{}, fmt.Errorf("image %q not preloaded", p)
}

func (r *memSceneResolver) Material(p string) (*resource.Material, error) {
	if mat, ok := r.s.materials[p]; ok && mat != nil {
		return mat, nil
	}
	return nil, fmt.Errorf("material %q not preloaded", p)
}

func (r *memSceneResolver) Particles(p string) (particles.Config, error) {
	if cfg, ok := r.s.particles[p]; ok {
		return cfg, nil
	}
	return particles.Config{}, fmt.Errorf("particles %q not preloaded", p)
}

func (r *memSceneResolver) Skeleton(p string) (*skeletal.SkeletonData, error) {
	if sd, ok := r.s.skeletons[p]; ok && sd != nil {
		return sd, nil
	}
	return nil, fmt.Errorf("skeleton %q not preloaded", p)
}

func (r *memSceneResolver) LDtkOptions() tilemap.LDtkOptions {
	if lr, ok := r.plan.scenes.(sceneformat.LDtkOptionsResolver); ok {
		return lr.LDtkOptions()
	}
	return tilemap.LDtkOptions{}
}

func cleanSceneRel(p string) string {
	rel := sceneRelPath(p)
	if rel == "" {
		return ""
	}
	return strings.TrimPrefix(path.Clean("/"+rel), "/")
}

func depMatchesKey(dep sceneformat.Dependency, key, sceneURI string, atlasMeta map[string]sceneAtlasPaths) bool {
	if key == "" {
		return false
	}
	if dep.Kind == sceneformat.DependencyAtlas {
		if matchURI(dep.Path, key) || matchURI(sceneAssetURI(sceneURI, dep.Path), key) {
			return true
		}
		meta := atlasMeta[dep.Path]
		jp := meta.jsonPath
		if jp == "" {
			jp = dep.Path
			if !strings.HasSuffix(strings.ToLower(jp), ".json") {
				jp += ".json"
			}
		}
		if matchURI(jp, key) || matchURI(sceneAssetURI(sceneURI, jp), key) {
			return true
		}
		if meta.imgPath != "" && (matchURI(meta.imgPath, key) || matchURI(sceneAssetURI(sceneURI, meta.imgPath), key)) {
			return true
		}
		return false
	}
	return matchURI(dep.Path, key) || matchURI(sceneAssetURI(sceneURI, dep.Path), key)
}

func (s *groupSceneState) matchSceneReload(spec assetSpec, key string, changedExplicit map[explicitAssetKey]bool) (bool, []explicitAssetKey) {
	plan, ok := s.plans[spec.name]
	if !ok || plan == nil {
		return false, nil
	}
	var matched []explicitAssetKey
	if key != "" {
		if matchURI(spec.uri, key) {
			return true, nil
		}
		for _, sub := range plan.subScenes {
			if matchURI(sub, key) || matchURI(sceneAssetURI(spec.uri, sub), key) {
				return true, nil
			}
		}
		for _, dep := range plan.deps {
			if depMatchesKey(dep, key, spec.uri, s.atlasMeta) {
				// If this dependency is supplied by an explicit user spec, let the explicit spec reload first
				// and trigger a rebuild via changedExplicit rather than shadowing it as a scene-owned dep.
				if owner, explicit := s.g.explicitDepOwner(dep); explicit {
					// Another group's scene loaded this atlas or image: that scene's reload replaces it and marks it in changedExplicit, so rebuild after it. memSceneResolver resolves no sounds, so a sound needs no rebuild.
					if dep.Kind != sceneformat.DependencySound && owner != s.g.name && !s.g.m.groups[owner].hasExplicitSpec(dep) {
						matched = append(matched, explicitAssetKey{group: owner, name: dep.Path})
					}
					continue
				}
				return true, nil
			}
		}
	}
	if len(changedExplicit) > 0 {
		for _, dep := range plan.deps {
			owner, explicit := s.g.explicitDepOwner(dep)
			if !explicit {
				continue
			}
			k := explicitAssetKey{group: owner, name: dep.Path}
			if changedExplicit[k] && !slices.Contains(matched, k) {
				matched = append(matched, k)
			}
		}
	}
	return false, matched
}

// hasExplicitSpec reports whether g registered dep itself with AddAtlas, AddSound, or AddImage, rather than loading it for one of its scenes.
func (g *Group) hasExplicitSpec(dep sceneformat.Dependency) bool {
	idx, ok := g.index[dep.Path]
	if !ok || g.specs[idx].generated {
		return false
	}
	switch dep.Kind {
	case sceneformat.DependencyAtlas:
		return g.specs[idx].kind == kindAtlas
	case sceneformat.DependencySound:
		return g.specs[idx].kind == kindSound
	case sceneformat.DependencyImage:
		return g.specs[idx].kind == kindImage
	}
	return false
}

// explicitDepOwner returns the owning group name if dep is supplied by a non-generated
// explicit spec on g or by the most recently registered loaded group on g.m (matching
// memSceneResolver and Manager lookup precedence).
func (g *Group) explicitDepOwner(dep sceneformat.Dependency) (string, bool) {
	switch dep.Kind {
	case sceneformat.DependencyAtlas:
		if idx, ok := g.index[dep.Path]; ok && !g.specs[idx].generated && g.specs[idx].kind == kindAtlas {
			return g.name, true
		}
		for i := len(g.m.groupOrder) - 1; i >= 0; i-- {
			other := g.m.groups[g.m.groupOrder[i]]
			if other == nil || other == g || other.state != stateLoaded {
				continue
			}
			if a, ok := other.atlases[dep.Path]; ok && a != nil {
				return other.name, true
			}
		}
	case sceneformat.DependencySound:
		if idx, ok := g.index[dep.Path]; ok && !g.specs[idx].generated && g.specs[idx].kind == kindSound {
			return g.name, true
		}
		for i := len(g.m.groupOrder) - 1; i >= 0; i-- {
			other := g.m.groups[g.m.groupOrder[i]]
			if other == nil || other == g || other.state != stateLoaded {
				continue
			}
			if snd, ok := other.sounds[dep.Path]; ok && snd != nil {
				return other.name, true
			}
		}
	case sceneformat.DependencyImage:
		if idx, ok := g.index[dep.Path]; ok && !g.specs[idx].generated && g.specs[idx].kind == kindImage {
			return g.name, true
		}
		for i := len(g.m.groupOrder) - 1; i >= 0; i-- {
			other := g.m.groups[g.m.groupOrder[i]]
			if other == nil || other == g || other.state != stateLoaded {
				continue
			}
			if _, ok := other.images[dep.Path]; ok {
				return other.name, true
			}
		}
	}
	return "", false
}

func (s *groupSceneState) isDepLoaded(dep sceneformat.Dependency) bool {
	g := s.g
	switch dep.Kind {
	case sceneformat.DependencyAtlas:
		if a, ok := g.atlases[dep.Path]; ok && a != nil {
			return true
		}
		_, ok := g.m.Atlas(dep.Path)
		return ok
	case sceneformat.DependencySound:
		if snd, ok := g.sounds[dep.Path]; ok && snd != nil {
			return true
		}
		_, ok := g.m.Sound(dep.Path)
		return ok
	case sceneformat.DependencyImage:
		if _, ok := g.images[dep.Path]; ok {
			return true
		}
		_, ok := g.m.Image(dep.Path)
		return ok
	case sceneformat.DependencyMaterial:
		mat, ok := s.materials[dep.Path]
		return ok && mat != nil
	case sceneformat.DependencyParticles:
		_, ok := s.particles[dep.Path]
		return ok
	case sceneformat.DependencySkeleton:
		sk, ok := s.skeletons[dep.Path]
		return ok && sk != nil
	default:
		if _, ok := s.files[dep.Path]; ok {
			return true
		}
		_, ok := g.bytes[dep.Path]
		return ok
	}
}

type sceneReloadJob struct {
	s    *groupSceneState
	g    *Group
	spec assetSpec
	sd   sceneSpecData
	caps sceneReadCaps

	readFn          func(context.Context, string) ([]byte, error)
	atlasScale      float32
	overridePath    string
	overrideData    []byte
	matchKey        string
	reloadAllDeps   bool
	bulk            bool
	directMatch     bool
	triggerExplicit []explicitAssetKey

	// Captured immutable snapshots from the engine goroutine.
	existingPlan   *scenePlan
	existingLoaded map[sceneformat.Dependency]bool
	explicitBound  map[sceneformat.Dependency]bool
	atlasMetaSnap  map[string]sceneAtlasPaths

	soundOnly        bool
	soundOnlyDepPath string

	// Outputs populated off the engine goroutine by fetch.
	resolved        *sceneformat.SceneDoc
	rawBytes        int64
	subScenes       []string
	deps            []sceneformat.Dependency
	chunkDirs       []string
	stagedAtlases   map[string]*sprite.Atlas
	stagedAtlasMeta map[string]sceneAtlasPaths
	stagedImages    map[string]core.ImageSource
	stagedMaterials map[string]*resource.Material
	stagedParticles map[string]particles.Config
	stagedSkeletons map[string]*skeletal.SkeletonData
	stagedFiles     map[string][]byte
	stagedSounds    map[string][]byte
	stagedDepBytes  map[string]int64
	err             error
}

func (s *groupSceneState) planSceneReload(
	spec assetSpec,
	readFn func(context.Context, string) ([]byte, error),
	atlasScale float32,
	overrideURI string,
	overrideData []byte,
	matchKey string,
	reloadAllDeps, bulk, directMatch bool,
	triggerExplicit []explicitAssetKey,
) sceneReloadTask {
	g := s.g
	sd, _ := spec.sceneData.(sceneSpecData)
	plan := s.plans[spec.name]

	existingLoaded := map[sceneformat.Dependency]bool{}
	explicitBound := map[sceneformat.Dependency]bool{}
	if plan != nil {
		for _, dep := range plan.deps {
			if s.isDepLoaded(dep) {
				existingLoaded[dep] = true
			}
		}
	}
	// Snapshot all explicit non-generated atlas/image/sound specs on g and loaded
	// atlases/images/sounds on other loaded groups in g.m (mirroring bindExistingSceneDep)
	// so newly referenced explicit assets in an edited scene are never shadowed or re-fetched.
	for _, sp := range g.specs {
		if sp.generated {
			continue
		}
		switch sp.kind {
		case kindAtlas:
			if a, ok := g.atlases[sp.name]; ok && a != nil {
				explicitBound[sceneformat.Dependency{Kind: sceneformat.DependencyAtlas, Path: sp.name}] = true
			}
		case kindSound:
			if snd, ok := g.sounds[sp.name]; ok && snd != nil {
				explicitBound[sceneformat.Dependency{Kind: sceneformat.DependencySound, Path: sp.name}] = true
			}
		case kindImage:
			if _, ok := g.images[sp.name]; ok {
				explicitBound[sceneformat.Dependency{Kind: sceneformat.DependencyImage, Path: sp.name}] = true
			}
		}
	}
	for _, groupName := range g.m.groupOrder {
		other := g.m.groups[groupName]
		if other == nil || other == g || other.state != stateLoaded {
			continue
		}
		for name, a := range other.atlases {
			if a != nil {
				explicitBound[sceneformat.Dependency{Kind: sceneformat.DependencyAtlas, Path: name}] = true
			}
		}
		for name, snd := range other.sounds {
			if snd != nil {
				explicitBound[sceneformat.Dependency{Kind: sceneformat.DependencySound, Path: name}] = true
			}
		}
		for name := range other.images {
			explicitBound[sceneformat.Dependency{Kind: sceneformat.DependencyImage, Path: name}] = true
		}
	}
	atlasMetaSnap := make(map[string]sceneAtlasPaths, len(s.atlasMeta))
	for k, v := range s.atlasMeta {
		atlasMetaSnap[k] = v
	}

	j := &sceneReloadJob{
		s:               s,
		g:               g,
		spec:            spec,
		sd:              sd,
		caps:            g.captureSceneReadCaps(),
		readFn:          readFn,
		atlasScale:      atlasScale,
		overridePath:    cleanSceneRel(overrideURI),
		overrideData:    overrideData,
		matchKey:        matchKey,
		reloadAllDeps:   reloadAllDeps,
		bulk:            bulk,
		directMatch:     directMatch,
		triggerExplicit: triggerExplicit,
		existingPlan:    plan,
		existingLoaded:  existingLoaded,
		explicitBound:   explicitBound,
		atlasMetaSnap:   atlasMetaSnap,
	}

	// Detect sound-only scene dependency updates so a corrupt sound file does not
	// trigger a spurious synchronous scene rebuild or Revision bump.
	if !reloadAllDeps && directMatch && len(triggerExplicit) == 0 && matchKey != "" && plan != nil && !matchURI(spec.uri, matchKey) {
		subMatched := false
		for _, sub := range plan.subScenes {
			if matchURI(sub, matchKey) || matchURI(sceneAssetURI(spec.uri, sub), matchKey) {
				subMatched = true
				break
			}
		}
		if !subMatched {
			var (
				matchedSoundPath string
				matchedNonSound  bool
			)
			for _, dep := range plan.deps {
				if explicitBound[dep] {
					continue
				}
				if depMatchesKey(dep, matchKey, spec.uri, atlasMetaSnap) {
					if dep.Kind == sceneformat.DependencySound {
						matchedSoundPath = dep.Path
					} else {
						matchedNonSound = true
						break
					}
				}
			}
			if matchedSoundPath != "" && !matchedNonSound {
				j.soundOnly = true
				j.soundOnlyDepPath = matchedSoundPath
			}
		}
	}

	return j
}

type sceneReloadResolver struct {
	ctx      context.Context
	readFile func(relPath string) ([]byte, error)
	caps     sceneReadCaps
	scenes   sceneformat.SceneResolver

	overridePath string
	overrideData []byte

	mu        sync.Mutex
	docCache  map[string]*sceneformat.SceneDoc
	fileCache map[string][]byte
	rawBytes  int64
}

func (r *sceneReloadResolver) Scene(p string) (*sceneformat.SceneDoc, error) {
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	if doc, ok := r.docCache[p]; ok {
		r.mu.Unlock()
		return doc, nil
	}
	r.mu.Unlock()

	var (
		doc *sceneformat.SceneDoc
		err error
	)
	rel := cleanSceneRel(p)
	if r.overridePath != "" && rel == r.overridePath {
		r.mu.Lock()
		r.rawBytes += int64(len(r.overrideData))
		r.mu.Unlock()
		doc, err = sceneformat.Parse(r.overrideData)
		if err != nil {
			err = loaderr.WithFile(err, p)
		}
	} else if r.caps.hasGroupReader {
		var data []byte
		data, err = r.readFile(p)
		if err == nil {
			r.mu.Lock()
			r.rawBytes += int64(len(data))
			r.mu.Unlock()
			doc, err = sceneformat.Parse(data)
			if err != nil {
				err = loaderr.WithFile(err, p)
			}
		} else if errors.Is(err, fs.ErrNotExist) && r.scenes != nil && r.ctx.Err() == nil {
			doc, err = r.scenes.Scene(p)
		}
	} else if r.scenes != nil {
		doc, err = r.scenes.Scene(p)
	} else {
		var data []byte
		data, err = r.readFile(p)
		if err == nil {
			r.mu.Lock()
			r.rawBytes += int64(len(data))
			r.mu.Unlock()
			doc, err = sceneformat.Parse(data)
			if err != nil {
				err = loaderr.WithFile(err, p)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.docCache[p] = doc
	r.mu.Unlock()
	return doc, nil
}

func (r *sceneReloadResolver) ReadFile(p string) ([]byte, error) {
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	if data, ok := r.fileCache[p]; ok {
		r.mu.Unlock()
		return data, nil
	}
	r.mu.Unlock()

	data, err := r.readFile(p)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.fileCache[p] = data
	r.mu.Unlock()
	return data, nil
}

func (j *sceneReloadJob) readReloadFile(ctx context.Context, relPath string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	clean := cleanSceneRel(relPath)
	if j.overridePath != "" && clean == j.overridePath {
		return j.overrideData, nil
	}
	uri := sceneAssetURI(j.spec.uri, relPath)
	fr, hasFR := j.sd.scenes.(sceneformat.FileResolver)
	if j.caps.hasGroupReader {
		data, err := j.readFn(ctx, uri)
		if err == nil {
			return data, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, fs.ErrNotExist) && hasFR {
			if fdata, ferr := fr.ReadFile(relPath); ferr == nil {
				return fdata, nil
			}
		}
		return nil, err
	}
	if hasFR {
		return fr.ReadFile(relPath)
	}
	return j.readFn(ctx, uri)
}

func (j *sceneReloadJob) fetch(ctx context.Context) {
	if !j.directMatch {
		// Triggered solely by an explicit asset reload (e.g. AddAtlas): no file
		// re-resolution needed; apply will rebuild against the updated explicit asset.
		return
	}
	readFile := func(rel string) ([]byte, error) {
		return j.readReloadFile(ctx, rel)
	}

	if j.soundOnly {
		data, err := readFile(j.soundOnlyDepPath)
		if err != nil {
			j.err = fmt.Errorf("assets: sound %q: read %q: %w", j.soundOnlyDepPath, j.soundOnlyDepPath, err)
			return
		}
		if len(data) == 0 {
			j.err = fmt.Errorf("assets: sound %q: file is empty", j.soundOnlyDepPath)
			return
		}
		j.stagedSounds = map[string][]byte{j.soundOnlyDepPath: data}
		return
	}

	wr := &sceneReloadResolver{
		ctx:          ctx,
		readFile:     readFile,
		caps:         j.caps,
		scenes:       j.sd.scenes,
		overridePath: j.overridePath,
		overrideData: j.overrideData,
		docCache:     make(map[string]*sceneformat.SceneDoc),
		fileCache:    make(map[string][]byte),
	}
	rel := sceneRelPath(j.spec.uri)
	rawDoc, err := wr.Scene(rel)
	var (
		resolved *sceneformat.SceneDoc
		allDeps  []sceneformat.Dependency
	)
	if err == nil {
		resolved, err = sceneformat.Resolve(rawDoc, wr)
	}
	if err == nil {
		allDeps, err = sceneformat.Dependencies(rawDoc, wr)
	}
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		j.err = fmt.Errorf("assets: scene %q: %w", j.spec.name, err)
		return
	}

	j.resolved = resolved
	j.rawBytes = wr.rawBytes
	for _, dep := range allDeps {
		if dep.Kind == sceneformat.DependencyScene {
			j.subScenes = append(j.subScenes, dep.Path)
			continue
		}
		if dep.Kind == sceneformat.DependencyChunks {
			j.chunkDirs = append(j.chunkDirs, dep.Path)
			continue
		}
		j.deps = append(j.deps, dep)
	}

	j.stagedDepBytes = map[string]int64{}
	for _, dep := range j.deps {
		if err := ctx.Err(); err != nil {
			j.err = fmt.Errorf("assets: scene %q: %w", j.spec.name, err)
			return
		}
		if j.explicitBound[dep] {
			continue
		}
		needsFetch := !j.existingLoaded[dep] || j.reloadAllDeps || depMatchesKey(dep, j.matchKey, j.spec.uri, j.atlasMetaSnap)
		if !needsFetch {
			continue
		}
		depName := depSpecName(dep.Kind, dep.Path)
		switch dep.Kind {
		case sceneformat.DependencyAtlas:
			atlas, rawLen, paths, aerr := loadSceneAtlasDepWithRead(ctx, readFile, j.caps, j.atlasScale, j.spec.uri, dep.Path, j.sd.scenes)
			if aerr != nil {
				j.err = fmt.Errorf("assets: scene %q: atlas %q: %w", j.spec.name, dep.Path, aerr)
				return
			}
			if j.stagedAtlases == nil {
				j.stagedAtlases = map[string]*sprite.Atlas{}
				j.stagedAtlasMeta = map[string]sceneAtlasPaths{}
			}
			j.stagedAtlases[dep.Path] = atlas
			j.stagedAtlasMeta[dep.Path] = paths
			j.stagedDepBytes[depName] = rawLen

		case sceneformat.DependencySound:
			data, serr := readFile(dep.Path)
			if serr != nil {
				if j.bulk && j.existingLoaded[dep] && (errors.Is(serr, fs.ErrNotExist) || errors.Is(serr, core.ErrAssetNotFound)) {
					continue
				}
				j.err = fmt.Errorf("assets: scene %q: sound %q: read %q: %w", j.spec.name, dep.Path, dep.Path, serr)
				return
			}
			if len(data) == 0 {
				j.err = fmt.Errorf("assets: scene %q: sound %q: file is empty", j.spec.name, dep.Path)
				return
			}
			if j.stagedSounds == nil {
				j.stagedSounds = map[string][]byte{}
			}
			j.stagedSounds[dep.Path] = data
			j.stagedDepBytes[depName] = int64(len(data))

		case sceneformat.DependencyImage:
			data, ierr := readFile(dep.Path)
			if ierr != nil {
				if j.bulk && j.existingLoaded[dep] && (errors.Is(ierr, fs.ErrNotExist) || errors.Is(ierr, core.ErrAssetNotFound)) {
					continue
				}
				j.err = fmt.Errorf("assets: scene %q: image %q: %w", j.spec.name, dep.Path, ierr)
				return
			}
			if j.stagedImages == nil {
				j.stagedImages = map[string]core.ImageSource{}
			}
			j.stagedImages[dep.Path] = core.ImageSource{URI: sceneAssetURI(j.spec.uri, dep.Path), Data: data}
			j.stagedDepBytes[depName] = int64(len(data))

		case sceneformat.DependencyMaterial:
			var (
				mat    *resource.Material
				rawLen int64
				merr   error
			)
			data, rerr := readFile(dep.Path)
			if rerr == nil {
				rawLen = int64(len(data))
				mat, merr = resource.ParseAs[*resource.Material](data)
				if merr != nil {
					merr = loaderr.WithFile(merr, dep.Path)
				}
			} else if mr, ok := j.sd.scenes.(sceneformat.MaterialResolver); ok && ctx.Err() == nil && errors.Is(rerr, fs.ErrNotExist) {
				mat, merr = mr.Material(dep.Path)
			} else {
				merr = rerr
			}
			if merr != nil {
				j.err = fmt.Errorf("assets: scene %q: material %q: %w", j.spec.name, dep.Path, merr)
				return
			}
			if j.stagedMaterials == nil {
				j.stagedMaterials = map[string]*resource.Material{}
			}
			j.stagedMaterials[dep.Path] = mat
			j.stagedDepBytes[depName] = rawLen

		case sceneformat.DependencyParticles:
			var (
				cfg    particles.Config
				rawLen int64
				perr   error
			)
			data, rerr := readFile(dep.Path)
			if rerr == nil {
				rawLen = int64(len(data))
				cfg, perr = particles.UnmarshalConfigYAML(data)
				if perr != nil {
					perr = loaderr.WithFile(perr, dep.Path)
				}
			} else if pr, ok := j.sd.scenes.(sceneformat.ParticlesResolver); ok && ctx.Err() == nil && errors.Is(rerr, fs.ErrNotExist) {
				cfg, perr = pr.Particles(dep.Path)
			} else {
				perr = rerr
			}
			if perr != nil {
				j.err = fmt.Errorf("assets: scene %q: particles %q: %w", j.spec.name, dep.Path, perr)
				return
			}
			if j.stagedParticles == nil {
				j.stagedParticles = map[string]particles.Config{}
			}
			j.stagedParticles[dep.Path] = cfg
			j.stagedDepBytes[depName] = rawLen

		case sceneformat.DependencySkeleton:
			var (
				skel   *skeletal.SkeletonData
				rawLen int64
				serr   error
			)
			data, rerr := readFile(dep.Path)
			if rerr == nil {
				rawLen = int64(len(data))
				skel, serr = skeletal.Load(data)
				if serr != nil {
					serr = loaderr.WithFile(serr, dep.Path)
				}
			} else if sr, ok := j.sd.scenes.(sceneformat.SkeletonResolver); ok && ctx.Err() == nil && errors.Is(rerr, fs.ErrNotExist) {
				skel, serr = sr.Skeleton(dep.Path)
			} else {
				serr = rerr
			}
			if serr != nil {
				j.err = fmt.Errorf("assets: scene %q: skeleton %q: %w", j.spec.name, dep.Path, serr)
				return
			}
			if j.stagedSkeletons == nil {
				j.stagedSkeletons = map[string]*skeletal.SkeletonData{}
			}
			j.stagedSkeletons[dep.Path] = skel
			j.stagedDepBytes[depName] = rawLen

		default:
			data, ferr := readFile(dep.Path)
			if ferr == nil && dep.Kind == sceneformat.DependencyTileset &&
				(strings.HasSuffix(strings.ToLower(dep.Path), ".yaml") || strings.HasSuffix(strings.ToLower(dep.Path), ".yml")) {
				if _, perr := tilemap.ParseTileset(data); perr != nil {
					ferr = loaderr.WithFile(perr, dep.Path)
				}
			}
			if ferr != nil {
				j.err = fmt.Errorf("assets: scene %q: %s %q: %w", j.spec.name, dep.Kind, dep.Path, ferr)
				return
			}
			if j.stagedFiles == nil {
				j.stagedFiles = map[string][]byte{}
			}
			j.stagedFiles[dep.Path] = data
			j.stagedDepBytes[depName] = int64(len(data))
		}
	}
}

func (j *sceneReloadJob) releaseUnused(_ *Manager) {}

func (j *sceneReloadJob) apply(m *Manager, replacedExplicit map[explicitAssetKey]bool) (bool, bool, bool, error) {
	if !j.directMatch {
		triggered := false
		for _, key := range j.triggerExplicit {
			if replacedExplicit[key] {
				triggered = true
				break
			}
		}
		if !triggered {
			return false, false, true, nil
		}
		if j.existingPlan == nil || j.existingPlan.resolved == nil {
			return false, false, true, nil
		}
		built, err := sceneformat.Build(j.existingPlan.resolved, &memSceneResolver{s: j.s, plan: j.existingPlan})
		if err != nil {
			return false, false, false, fmt.Errorf("assets: scene %q: %w", j.spec.name, err)
		}
		j.s.scenes[j.spec.name] = built
		return true, false, false, nil
	}

	if j.err != nil {
		return false, false, false, j.err
	}

	g, s := j.g, j.s
	if j.soundOnly {
		for depPath, data := range j.stagedSounds {
			g.startSoundReload(depPath, data, depSpecName(sceneformat.DependencySound, depPath))
		}
		return false, true, false, nil
	}

	newPlan := &scenePlan{
		specName:  j.spec.name,
		sceneURI:  j.spec.uri,
		scenes:    j.sd.scenes,
		resolved:  j.resolved,
		subScenes: j.subScenes,
		deps:      j.deps,
		chunkDirs: j.chunkDirs,
	}

	// Temporarily update existing *sprite.Atlas pointers in place so sceneformat.Build
	// binds to the canonical atlas pointers; restore them if Build fails.
	type savedAtlas struct {
		ptr  *sprite.Atlas
		prev sprite.Atlas
	}
	var swappedAtlases []savedAtlas
	for depPath, nextAtlas := range j.stagedAtlases {
		if cur, ok := g.atlases[depPath]; ok && cur != nil {
			swappedAtlases = append(swappedAtlases, savedAtlas{ptr: cur, prev: *cur})
			*cur = *nextAtlas
		}
	}

	built, err := sceneformat.Build(j.resolved, &stagedSceneResolver{
		base: &memSceneResolver{s: s, plan: newPlan},
		job:  j,
	})
	if err != nil {
		for _, sa := range swappedAtlases {
			*sa.ptr = sa.prev
		}
		return false, false, false, fmt.Errorf("assets: scene %q: %w", j.spec.name, err)
	}

	// Commit staged dependencies now that sceneformat.Build succeeded.
	if s.files == nil {
		s.files = map[string][]byte{}
	}
	if s.materials == nil {
		s.materials = map[string]*resource.Material{}
	}
	if s.particles == nil {
		s.particles = map[string]particles.Config{}
	}
	if s.skeletons == nil {
		s.skeletons = map[string]*skeletal.SkeletonData{}
	}
	if s.atlasMeta == nil {
		s.atlasMeta = map[string]sceneAtlasPaths{}
	}
	if g.rawBytes == nil {
		g.rawBytes = map[string]int64{}
	}

	for depPath, nextAtlas := range j.stagedAtlases {
		if cur, ok := g.atlases[depPath]; !ok || cur == nil {
			g.atlases[depPath] = nextAtlas
		}
		if paths, ok := j.stagedAtlasMeta[depPath]; ok {
			s.atlasMeta[depPath] = paths
		}
		m.trackAtlasMemory(g, assetSpec{name: depPath})
	}
	for depPath, img := range j.stagedImages {
		g.images[depPath] = img
		m.trackImageMemory(g, assetSpec{name: depPath}, core.Size{})
	}
	for depPath, mat := range j.stagedMaterials {
		s.materials[depPath] = mat
	}
	for depPath, cfg := range j.stagedParticles {
		s.particles[depPath] = cfg
	}
	for depPath, skel := range j.stagedSkeletons {
		s.skeletons[depPath] = skel
	}
	for depPath, data := range j.stagedFiles {
		s.files[depPath] = data
		if idx, ok := g.index[depPath]; !ok || g.specs[idx].generated {
			g.bytes[depPath] = data
			m.trackBytesMemory(g, assetSpec{name: depPath})
		}
	}
	for depName, sz := range j.stagedDepBytes {
		g.rawBytes[depName] = sz
	}
	// A scene in another group may draw these atlases and images too (bindExistingSceneDep); mark them so its trigger-only rebuild, applied after this one, runs.
	for depPath := range j.stagedAtlases {
		replacedExplicit[explicitAssetKey{group: g.name, name: depPath}] = true
	}
	for depPath := range j.stagedImages {
		replacedExplicit[explicitAssetKey{group: g.name, name: depPath}] = true
	}

	// Register any newly discovered generated kindSceneDep specs so Stats and Release stay consistent.
	addedSpecs := 0
	for _, dep := range j.deps {
		if depName, _, existing := g.bindExistingSceneDep(dep); existing {
			if depName != "" {
				newPlan.depSpecs = append(newPlan.depSpecs, depName)
			}
			continue
		}
		depName := depSpecName(dep.Kind, dep.Path)
		newPlan.depSpecs = append(newPlan.depSpecs, depName)
		if _, exists := g.index[depName]; !exists {
			depSpec := assetSpec{
				name:      depName,
				kind:      kindSceneDep,
				uri:       sceneAssetURI(j.spec.uri, dep.Path),
				generated: true,
				sceneData: sceneSpecData{
					scenes:   j.sd.scenes,
					depKind:  dep.Kind,
					depPath:  dep.Path,
					sceneURI: j.spec.uri,
				},
			}
			g.index[depName] = len(g.specs)
			g.specs = append(g.specs, depSpec)
			g.loadedSpecs[depName] = true
			g.loaded++
			addedSpecs++
		}
	}
	if addedSpecs > 0 {
		m.cx.Batch(func() {
			g.totalSig.Set(len(g.specs))
			g.loadedSig.Set(g.loaded)
		})
	}

	s.plans[j.spec.name] = newPlan
	s.scenes[j.spec.name] = built
	g.rawBytes[j.spec.name] = j.rawBytes

	for depPath, data := range j.stagedSounds {
		g.startSoundReload(depPath, data, depSpecName(sceneformat.DependencySound, depPath))
	}
	return true, len(j.stagedSounds) > 0, false, nil
}

// stagedSceneResolver serves newly fetched scene dependencies ahead of the group's
// existing preloaded maps during sceneformat.Build, leaving existing maps untouched
// if Build fails.
type stagedSceneResolver struct {
	base *memSceneResolver
	job  *sceneReloadJob
}

func (r *stagedSceneResolver) Atlas(name string) (*sprite.Atlas, error) {
	if a, ok := r.job.g.atlases[name]; ok && a != nil {
		return a, nil
	}
	if a, ok := r.job.stagedAtlases[name]; ok && a != nil {
		return a, nil
	}
	return r.base.Atlas(name)
}

func (r *stagedSceneResolver) ReadFile(p string) ([]byte, error) {
	if data, ok := r.job.stagedFiles[p]; ok {
		return data, nil
	}
	return r.base.ReadFile(p)
}

func (r *stagedSceneResolver) Image(p string) (core.ImageSource, error) {
	if img, ok := r.job.stagedImages[p]; ok {
		return img, nil
	}
	return r.base.Image(p)
}

func (r *stagedSceneResolver) Material(p string) (*resource.Material, error) {
	if mat, ok := r.job.stagedMaterials[p]; ok && mat != nil {
		return mat, nil
	}
	return r.base.Material(p)
}

func (r *stagedSceneResolver) Particles(p string) (particles.Config, error) {
	if cfg, ok := r.job.stagedParticles[p]; ok {
		return cfg, nil
	}
	return r.base.Particles(p)
}

func (r *stagedSceneResolver) Skeleton(p string) (*skeletal.SkeletonData, error) {
	if sd, ok := r.job.stagedSkeletons[p]; ok && sd != nil {
		return sd, nil
	}
	return r.base.Skeleton(p)
}

func (r *stagedSceneResolver) LDtkOptions() tilemap.LDtkOptions {
	return r.base.LDtkOptions()
}
