package assets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"sync"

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

type scenePlan struct {
	specName string
	sceneURI string
	scenes   sceneformat.SceneResolver
	resolved *sceneformat.SceneDoc
	depSpecs []string
}

type groupSceneState struct {
	g         *Group
	scenes    map[string]*sceneformat.BuiltScene
	plans     map[string]*scenePlan
	files     map[string][]byte
	materials map[string]*resource.Material
	particles map[string]particles.Config
	skeletons map[string]*skeletal.SkeletonData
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
// During Load, the scene file and any scenes it instances or inherits are read
// and resolved off the engine goroutine, every resource the scene depends on
// (atlases, images, tilemaps, tilesets, materials, particles, models, sounds,
// and skeletal rigs) is added to the group so progress counts it and loaded off
// the engine goroutine, and sceneformat.Build runs on the engine goroutine once
// all dependencies are ready without reading any file synchronously.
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
					continue
				}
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
		// tilemap, tileset, model: load raw bytes off-thread and cache in files/bytes.
		s.startSceneFileDep(gen, loadCtx, readFn, caps, spec, sd)
	}
}

func (s *groupSceneState) startSceneAtlasDep(gen uint64, loadCtx context.Context, readFn func(context.Context, string) ([]byte, error), caps sceneReadCaps, atlasScale float32, spec assetSpec, sd sceneSpecData) {
	g := s.g
	go func() {
		atlas, rawLen, err := s.loadSceneAtlasDep(loadCtx, gen, readFn, caps, atlasScale, spec, sd)
		g.m.postWithCleanup(nil, func() {
			if !g.isActive(gen) {
				return
			}
			if err != nil {
				g.failLoad(gen, fmt.Errorf("assets: atlas %q: %w", sd.depPath, err))
				return
			}
			g.atlases[sd.depPath] = atlas
			g.rawBytes[spec.name] = rawLen
			g.m.trackAtlasMemory(g, assetSpec{name: sd.depPath})
			g.completeItem(gen, spec.name)
		})
	}()
}

func (s *groupSceneState) loadSceneAtlasDep(ctx context.Context, gen uint64, readFn func(context.Context, string) ([]byte, error), caps sceneReadCaps, atlasScale float32, spec assetSpec, sd sceneSpecData) (*sprite.Atlas, int64, error) {
	g := s.g
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if ar, ok := sd.scenes.(sceneformat.AssetResolver); ok && !caps.hasReadAsset {
		if a, err := ar.Atlas(sd.depPath); err == nil && a != nil {
			return a, 0, nil
		}
	}

	jsonPath := sd.depPath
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
			data, err = g.readSceneFile(ctx, gen, readFn, caps, spec.name, sd.sceneURI, variantPath, sd.scenes)
			if err != nil && ctx.Err() == nil && isNotFoundError(err) {
				chosenPath = jsonPath
				data, err = g.readSceneFile(ctx, gen, readFn, caps, spec.name, sd.sceneURI, jsonPath, sd.scenes)
			}
		} else {
			data, err = g.readSceneFile(ctx, gen, readFn, caps, spec.name, sd.sceneURI, jsonPath, sd.scenes)
		}
	} else {
		data, err = g.readSceneFile(ctx, gen, readFn, caps, spec.name, sd.sceneURI, jsonPath, sd.scenes)
	}
	jsonPath = chosenPath
	if err != nil {
		if ar, ok := sd.scenes.(sceneformat.AssetResolver); ok && ctx.Err() == nil {
			if a, aerr := ar.Atlas(sd.depPath); aerr == nil && a != nil {
				return a, 0, nil
			}
		}
		return nil, 0, fmt.Errorf("read %q: %w", jsonPath, err)
	}

	var meta struct {
		Meta struct {
			Image string `json:"image"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, 0, loaderr.WithFile(err, jsonPath)
	}

	var (
		img    core.ImageSource
		imgLen int64
	)
	if ref := meta.Meta.Image; ref != "" {
		if strings.ContainsRune(ref, '\\') || path.IsAbs(ref) {
			return nil, 0, fmt.Errorf("%s: invalid meta.image %q", jsonPath, ref)
		}
		imgPath := path.Join(path.Dir(jsonPath), ref)
		if !fs.ValidPath(imgPath) {
			return nil, 0, fmt.Errorf("%s: meta.image %q leads outside project root", jsonPath, ref)
		}
		imgData, err := g.readSceneFile(ctx, gen, readFn, caps, spec.name, sd.sceneURI, imgPath, sd.scenes)
		if err != nil {
			return nil, 0, fmt.Errorf("%s: meta.image %q: %w", jsonPath, imgPath, err)
		}
		img = core.ImageSource{
			URI:  sceneAssetURI(sd.sceneURI, imgPath),
			Data: imgData,
		}
		imgLen = int64(len(imgData))
	}

	atlas, err := sprite.LoadAtlas(img, data)
	if err != nil {
		return nil, 0, loaderr.WithFile(err, jsonPath)
	}
	return atlas, int64(len(data)) + imgLen, nil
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
		g.m.postWithCleanup(nil, func() {
			if !g.isActive(gen) {
				return
			}
			if err != nil {
				g.failLoad(gen, fmt.Errorf("assets: image %q: %w", sd.depPath, err))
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
	return nil, fmt.Errorf("file %q not preloaded", p)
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
