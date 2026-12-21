package assets

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/devimage"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

// Reload replaces the loaded assets that were read from uri with data, the file's new contents, and returns the names of the assets it replaced (or scheduled for async audio decode), in the order of their groups and of the assets in each; hot reload (tooling/hotreload's Watcher.WatchAssets) calls it when a file changes on disk. It runs on the engine goroutine, as the Manager's other methods do.
//
// An atlas whose JSON is uri is parsed again with sprite.LoadAtlas, and one whose image is uri draws data from then on, its frames unchanged; either way the *sprite.Atlas the group holds is updated in place, so code that kept the pointer sees the edit. An image whose source is uri shows data, and raw bytes read from uri become data. A custom asset (AddCustom, AddCustomSized, AddCustomLoader, or AddStepped) re-runs its loader (off the engine goroutine for custom and sized loaders, on the engine goroutine for stepped loaders), releases the replaced value via its release hook, and preserves the previous value on error. A sound whose URI is uri decodes data asynchronously through audio.LoadSound, swaps the *audio.Sound atomically, and increments Revision once decoding succeeds; the previous *audio.Sound stays open, still playing and playable, until the group is released, so a game that kept it should fetch the sound again after Revision changes to hear the edit; decode errors preserve the previous sound and, since Reload has returned by then, go to the WithOnReloadError callback. A scene (AddScene) re-resolves and rebuilds its *sceneformat.BuiltScene whenever uri matches the scene file, an inherited or instanced sub-scene, or any transitive dependency (tilemap, tileset, material, 2D or 3D particle emitter, particle effect or an emitter file it names, skeleton, model, atlas, image, or sound), preserving the previous scene on parse or build errors.
//
// For an image, an atlas's too, that ships in several densities (core.ImageSource.Scales), uri is the file the screen's pixel ratio picks, such as "asset:hero@2x.png" on a 2x screen, and the image keeps that file's name and so its density; saving a density the screen does not show changes nothing. Assets a group has not loaded are skipped, as are files that a group reads from the file system SetFS mounted on it, such as a DLC pack overriding the base file at uri.
//
// When it replaces anything synchronously, Reload increments Revision once so a core.Canvas or core.Effect that reads Revision draws or runs again; async sound reloads increment Revision when their decode completes.
func (m *Manager) Reload(uri string, data []byte) ([]string, error) {
	if m == nil || m.isDisposed() {
		return nil, nil
	}
	same := func(a, b string) bool { return normalizeURI(a) == normalizeURI(b) }
	ratio := core.Untracked(m.cx, func() float32 { return m.cx.Env().PixelRatio() })
	atlasScale := m.effectiveAtlasScale()

	type reloadEntry struct {
		groupIdx int
		specIdx  int
		name     string
		job      *reloadJob
		done     bool
	}

	var (
		entries          []reloadEntry
		offThreadJobs    []*reloadJob
		errs             []error
		replacedExplicit = map[explicitAssetKey]bool{}
		syncReplaced     bool
	)

	// Pass 1: handle direct non-scene assets (atlases, images, bytes, custom, sounds).
	for gi, groupName := range m.groupOrder {
		g, ok := m.groups[groupName]
		if !ok || g.state != stateLoaded {
			continue
		}
		for si, rawSpec := range g.specs {
			if rawSpec.generated {
				continue
			}
			spec := m.resolveSpec(rawSpec)
			switch spec.kind {
			case kindAtlas:
				cur, ok := g.atlases[spec.name]
				if !ok || cur == nil {
					continue
				}
				jsonURI := g.atlasURIs[spec.name]
				if jsonURI == "" {
					jsonURI = spec.uri
				}
				if matchURI(jsonURI, uri) {
					if g.readsFromPack(jsonURI) {
						continue
					}
					next, err := sprite.LoadAtlas(cur.Image, data)
					if err != nil {
						errs = append(errs, fmt.Errorf("assets: atlas %q: %w", spec.name, err))
						continue
					}
					*cur = *next
					if g.rawBytes == nil {
						g.rawBytes = map[string]int64{}
					}
					g.rawBytes[spec.name] = int64(len(data))
				} else if img, ok := devimage.Reloaded(spec.img, uri, data, ratio, same); ok {
					cur.Image = img
				} else {
					continue
				}
				g.m.trackReloadedMemory(g, spec)
				replacedExplicit[explicitAssetKey{group: g.name, name: spec.name}] = true
				syncReplaced = true
				entries = append(entries, reloadEntry{groupIdx: gi, specIdx: si, name: spec.name, done: true})

			case kindImage:
				if _, ok := g.images[spec.name]; !ok {
					continue
				}
				img, ok := devimage.Reloaded(spec.img, uri, data, ratio, same)
				if !ok {
					continue
				}
				g.images[spec.name] = img
				if g.rawBytes == nil {
					g.rawBytes = map[string]int64{}
				}
				g.rawBytes[spec.name] = int64(len(data))
				g.m.trackReloadedMemory(g, spec)
				replacedExplicit[explicitAssetKey{group: g.name, name: spec.name}] = true
				syncReplaced = true
				entries = append(entries, reloadEntry{groupIdx: gi, specIdx: si, name: spec.name, done: true})

			case kindBytes:
				if _, ok := g.bytes[spec.name]; !ok || !matchURI(spec.uri, uri) || g.readsFromPack(spec.uri) {
					continue
				}
				g.dropSharedHandle(spec.name)
				g.bytes[spec.name] = data
				g.m.trackReloadedMemory(g, spec)
				replacedExplicit[explicitAssetKey{group: g.name, name: spec.name}] = true
				syncReplaced = true
				entries = append(entries, reloadEntry{groupIdx: gi, specIdx: si, name: spec.name, done: true})

			case kindCustom:
				if _, ok := g.custom[spec.name]; !ok || !matchURI(spec.uri, uri) || g.readsFromPack(spec.uri) {
					continue
				}
				j := &reloadJob{
					g:            g,
					gen:          g.gen,
					spec:         spec,
					inMemoryData: true,
					data:         data,
					res: ReloadedAsset{
						Group: g.name,
						Name:  spec.name,
						Kind:  assetKindName(spec.kind),
						URI:   specURI(spec),
					},
				}
				offThreadJobs = append(offThreadJobs, j)
				entries = append(entries, reloadEntry{groupIdx: gi, specIdx: si, name: spec.name, job: j})

			case kindSound:
				s, ok := g.sounds[spec.name]
				if !ok || s == nil || spec.sound.URI == "" || !matchURI(spec.sound.URI, uri) || g.readsFromPack(spec.sound.URI) {
					continue
				}
				if len(data) == 0 {
					errs = append(errs, fmt.Errorf("assets: sound %q: file is empty", spec.name))
					continue
				}
				g.startSoundReload(spec.name, data, "")
				entries = append(entries, reloadEntry{groupIdx: gi, specIdx: si, name: spec.name, done: true})
			}
		}
	}

	// Pass 2: match loaded scenes whose file, sub-scenes, or transitive dependencies changed.
	for gi, groupName := range m.groupOrder {
		g, ok := m.groups[groupName]
		if !ok || g.state != stateLoaded || g.scene == nil {
			continue
		}
		matchKey := uri
		var overrideData []byte = data
		if g.readsFromPack(uri) {
			matchKey = ""
			overrideData = nil
		}
		for si, rawSpec := range g.specs {
			if rawSpec.kind != kindScene {
				continue
			}
			spec := m.resolveSpec(rawSpec)
			if !g.scene.sceneLoaded(spec.name) {
				continue
			}
			directMatch, explicitTriggers := g.scene.matchSceneReload(spec, matchKey, replacedExplicit)
			if !directMatch && len(explicitTriggers) == 0 {
				continue
			}
			task := g.scene.planSceneReload(spec, g.reloadReadAssetFunc(), atlasScale, matchKey, overrideData, matchKey, false, false, directMatch, explicitTriggers)
			j := &reloadJob{
				g:                g,
				gen:              g.gen,
				spec:             spec,
				sceneTask:        task,
				sceneTriggerOnly: !directMatch,
				res: ReloadedAsset{
					Group: g.name,
					Name:  spec.name,
					Kind:  assetKindName(spec.kind),
					URI:   specURI(spec),
				},
			}
			offThreadJobs = append(offThreadJobs, j)
			entries = append(entries, reloadEntry{groupIdx: gi, specIdx: si, name: spec.name, job: j})
		}
	}

	// Run any off-thread custom loaders and scene resolution/dep fetches.
	if len(offThreadJobs) > 0 {
		ctx := m.ctx
		jobs := offThreadJobs
		done := make(chan struct{})
		go func(jobs []*reloadJob) {
			defer close(done)
			for _, j := range jobs {
				if ctx.Err() != nil {
					return
				}
				j.fetch(ctx)
			}
		}(jobs)
		select {
		case <-done:
		case <-ctx.Done():
			go func(jobs []*reloadJob) {
				<-done
				for _, j := range jobs {
					j.releaseUnused(m)
				}
			}(jobs)
			errs = append(errs, ctx.Err())
			offThreadJobs = nil
		}
		if len(offThreadJobs) > 0 && ctx.Err() != nil {
			for _, j := range offThreadJobs {
				j.releaseUnused(m)
			}
			errs = append(errs, ctx.Err())
			offThreadJobs = nil
		}

		// Apply custom jobs before scene jobs.
		for _, j := range offThreadJobs {
			if j.spec.kind == kindScene {
				continue
			}
			if j.apply(ctx, m, replacedExplicit) {
				syncReplaced = true
				replacedExplicit[explicitAssetKey{group: j.g.name, name: j.spec.name}] = true
			}
			if j.res.Err != nil {
				errs = append(errs, j.res.Err)
			}
		}
		// Scenes that re-read their files apply before scenes that only rebuild against assets another scene's reload replaced.
		for _, triggerOnly := range []bool{false, true} {
			for _, j := range offThreadJobs {
				if j.spec.kind != kindScene || j.sceneTriggerOnly != triggerOnly {
					continue
				}
				if j.apply(ctx, m, replacedExplicit) {
					syncReplaced = true
				}
				if j.res.Err != nil {
					errs = append(errs, j.res.Err)
				}
			}
		}
	}

	// Collect replaced/scheduled names in deterministic (group, spec) order.
	slices.SortStableFunc(entries, func(a, b reloadEntry) int {
		if a.groupIdx != b.groupIdx {
			return a.groupIdx - b.groupIdx
		}
		return a.specIdx - b.specIdx
	})
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.done {
			names = append(names, e.name)
			continue
		}
		if e.job != nil && (e.job.replaced || e.job.asyncSound) && !e.job.ignored && e.job.res.Err == nil {
			names = append(names, e.name)
		}
	}
	if syncReplaced {
		m.revision.Set(m.revision.GetUntracked() + 1)
	}
	return names, errors.Join(errs...)
}

// startSoundReload decodes data asynchronously through audio.LoadSound on the engine goroutine, atomically swaps g.sounds[name], updates memory accounting (and optional extraRawKey in g.rawBytes), and increments Revision on success. Decode errors preserve the previous working sound, leave Revision unchanged, and go to the WithOnReloadError callback.
//
// The replaced *audio.Sound is retired rather than closed: the game may hold it from Group.Sound or Manager.Sound (for a sound.Mixer effect, say) or be playing it, and NSGo's audio.Sound has no way to swap its data in place, so closing it would end those playbacks and make every later Play on it silent. Retired sounds close when the group releases the name or its values.
func (g *Group) startSoundReload(name string, data []byte, extraRawKey string) {
	m := g.m
	gen := g.gen
	if g.soundReloadGen == nil {
		g.soundReloadGen = map[string]uint64{}
	}
	g.soundReloadGen[name]++
	reloadGen := g.soundReloadGen[name]
	dataLen := int64(len(data))

	m.cx.Run(func() {
		audio.LoadSound(m.cx, audio.Source{Data: data}, func(next *audio.Sound, err error) {
			if m.isDisposed() || g.gen != gen || g.state != stateLoaded || g.soundReloadGen[name] != reloadGen {
				if next != nil {
					next.Close()
				}
				return
			}
			if err != nil {
				if next != nil {
					next.Close()
				}
				if m.onReloadError != nil {
					m.onReloadError(g.name, name, fmt.Errorf("assets: sound %q: %w", name, err))
				}
				return
			}
			old := g.sounds[name]
			g.sounds[name] = next
			if g.rawBytes == nil {
				g.rawBytes = map[string]int64{}
			}
			g.rawBytes[name] = dataLen
			if extraRawKey != "" {
				g.rawBytes[extraRawKey] = dataLen
			}
			if old != nil && old != next {
				if g.retiredSounds == nil {
					g.retiredSounds = map[string][]*audio.Sound{}
				}
				g.retiredSounds[name] = append(g.retiredSounds[name], old)
			}
			m.trackSoundMemory(g, assetSpec{name: name})
			m.revision.Set(m.revision.GetUntracked() + 1)
		})
	})
}

// readsFromPack reports whether g reads uri from the file system SetFS mounted on it, such as a DLC pack's, rather than from the Manager's reader: the pack has the file, so the group shows the pack's copy and a change to the base file is not one it sees.
func (g *Group) readsFromPack(uri string) bool {
	if g.fs == nil {
		return false
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(uri, "asset:"), "/")
	if !fs.ValidPath(rel) {
		return false
	}
	_, err := fs.Stat(g.fs, rel)
	return err == nil
}

// Revision counts the Reload, ReloadAsset, ReloadGroup, and async sound reload completions that replaced at least one asset; each adds one. Reading it inside a core.Canvas Draw callback or a core.Effect subscribes to later reloads.
func (m *Manager) Revision() int {
	return m.revision.Get()
}

// normalizeURI returns uri with an "asset:" path cleaned and without a leading slash, as the default reader resolves it, so "asset:/ui/../hero.json" and "asset:hero.json" name the same file.
func normalizeURI(uri string) string {
	rel, ok := strings.CutPrefix(uri, "asset:")
	if !ok {
		return uri
	}
	return "asset:" + strings.TrimPrefix(path.Clean("/"+rel), "/")
}

// ReloadedAsset describes one loaded asset that ReloadAsset or ReloadGroup matched. Err holds a read or parse failure, after which the previous asset stays in place. Skipped says why an asset was left unchanged without an error.
type ReloadedAsset struct {
	Group   string
	Name    string
	Kind    string
	URI     string
	Bytes   int64
	Frames  int
	Skipped string
	Err     error
}

// Reasons ReloadAsset and ReloadGroup give in ReloadedAsset.Skipped.
const (
	// SkippedSound is retained for backwards compatibility; file-backed sounds now reload asynchronously through audio.LoadSound, while inline sounds without a file URI use SkippedNoFile.
	SkippedSound = "sounds are not reloaded in place"
	// SkippedNoFile marks an image or sound with no file behind it, such as one registered with in-memory pixels or inline bytes, or, in ReloadGroup, one whose URI the group's reader cannot find.
	SkippedNoFile = "no file to reload from"
	// SkippedDensity marks an image file at a density the screen does not show, so replacing it would change nothing on screen.
	SkippedDensity = "file is at a density the screen does not show"
)

// ReloadAsset reloads the loaded assets that match key by asset name, URI, relative path, or (for scenes) inherited/instanced sub-scene or transitive dependency path, reading fresh bytes through each group's reader (the group's FS, Manager.ReadAsset, or the Manager's FS). When groupName is non-empty, only that group is searched. It returns an empty slice and a nil error when no loaded asset matches key, and an error when groupName names no group.
//
// The reads, atlas parses, custom loaders, and scene resolution/dependency fetches run off the engine goroutine, as they do in Group.Load, while ReloadAsset waits for them, so a reader or loader must not wait on the engine goroutine. When ctx is done first, ReloadAsset returns ctx's error and changes nothing. The results are applied on the engine goroutine: an atlas is updated in place (*cur = *next), so the *sprite.Atlas pointers the game holds stay valid; custom assets release their replaced values; scenes rebuild their *sceneformat.BuiltScene; file-backed sounds decode asynchronously through audio.LoadSound and increment Revision once decoding completes, keeping the replaced *audio.Sound open until the group is released; a decode error arrives after ReloadAsset returns, through the WithOnReloadError callback. A failed read, parse, or build leaves the previous asset in place and is reported both in the item's Err and in the joined error. Images or sounds with no file behind them and image files at a density the screen does not show are reported in Skipped and left unchanged. Revision goes up by one when at least one asset was replaced synchronously.
//
// Call ReloadAsset on the engine goroutine.
func (m *Manager) ReloadAsset(ctx context.Context, groupName, key string) ([]ReloadedAsset, error) {
	if m == nil || m.isDisposed() {
		return nil, errors.New("assets: manager is disposed")
	}
	if ctx == nil {
		ctx = m.ctx
	}
	var groups []*Group
	if groupName != "" {
		g, ok := m.groups[groupName]
		if !ok {
			return nil, fmt.Errorf("assets: group %q not found", groupName)
		}
		groups = []*Group{g}
	} else {
		groups = make([]*Group, 0, len(m.groupOrder))
		for _, name := range m.groupOrder {
			if g, ok := m.groups[name]; ok {
				groups = append(groups, g)
			}
		}
	}

	ratio := core.Untracked(m.cx, func() float32 { return m.cx.Env().PixelRatio() })
	atlasScale := m.effectiveAtlasScale()

	type orderedJob struct {
		groupIdx int
		specIdx  int
		job      *reloadJob
	}

	var (
		planned           []orderedJob
		candidateExplicit = map[explicitAssetKey]bool{}
	)

	// Pass 1: non-scene, non-generated specs.
	for gi, g := range groups {
		if g.state != stateLoaded {
			continue
		}
		for si, rawSpec := range g.specs {
			if rawSpec.generated || rawSpec.kind == kindScene {
				continue
			}
			spec := m.resolveSpec(rawSpec)
			matchMode, matchedURI := matchSpec(spec, key, ratio)
			if matchMode == specMatchNone {
				if rawMode, _ := matchSpec(rawSpec, key, ratio); rawMode != specMatchNone {
					matchMode = specMatchName
					matchedURI = ""
				}
			}
			if matchMode == specMatchNone || !g.isSpecLoaded(spec) {
				continue
			}
			j := g.planReload(spec, matchMode, matchedURI, ratio, atlasScale, false)
			planned = append(planned, orderedJob{groupIdx: gi, specIdx: si, job: j})
			candidateExplicit[explicitAssetKey{group: g.name, name: spec.name}] = true
		}
	}

	// Pass 2: scenes (direct match, sub-scene/dep match, or explicit-dep trigger).
	for gi, g := range groups {
		if g.state != stateLoaded || g.scene == nil {
			continue
		}
		for si, rawSpec := range g.specs {
			if rawSpec.kind != kindScene {
				continue
			}
			spec := m.resolveSpec(rawSpec)
			if !g.isSpecLoaded(spec) {
				continue
			}
			directScene := spec.name == key || matchURI(spec.uri, key) || rawSpec.name == key || matchURI(rawSpec.uri, key)
			var (
				directDep        bool
				explicitTriggers []explicitAssetKey
			)
			if !directScene {
				directDep, explicitTriggers = g.scene.matchSceneReload(spec, key, candidateExplicit)
			}
			if !directScene && !directDep && len(explicitTriggers) == 0 {
				continue
			}
			reloadAll := directScene
			task := g.scene.planSceneReload(spec, g.reloadReadAssetFunc(), atlasScale, "", nil, key, reloadAll, false, directScene || directDep, explicitTriggers)
			j := &reloadJob{
				g:         g,
				gen:       g.gen,
				spec:      spec,
				ratio:     ratio,
				readFn:    g.reloadReadAssetFunc(),
				sceneTask: task,
				// A scene matched only through explicitTriggers rebuilds without re-reading its files.
				sceneTriggerOnly: !directScene && !directDep,
				res: ReloadedAsset{
					Group: g.name,
					Name:  spec.name,
					Kind:  assetKindName(spec.kind),
					URI:   specURI(spec),
				},
			}
			planned = append(planned, orderedJob{groupIdx: gi, specIdx: si, job: j})
		}
	}

	slices.SortStableFunc(planned, func(a, b orderedJob) int {
		if a.groupIdx != b.groupIdx {
			return a.groupIdx - b.groupIdx
		}
		return a.specIdx - b.specIdx
	})
	jobs := make([]*reloadJob, len(planned))
	for i, p := range planned {
		jobs[i] = p.job
	}
	return m.runReloads(ctx, jobs)
}

// ReloadGroup reloads every loaded asset in the named group in place, as ReloadAsset does for one key. Images and sounds whose file the group's reader cannot find are reported as skipped rather than failed, so a group that mixes files with generated textures or platform-bundled sounds reloads cleanly.
//
// Call ReloadGroup on the engine goroutine.
func (m *Manager) ReloadGroup(ctx context.Context, groupName string) ([]ReloadedAsset, error) {
	if m == nil || m.isDisposed() {
		return nil, errors.New("assets: manager is disposed")
	}
	g, ok := m.groups[groupName]
	if !ok {
		return nil, fmt.Errorf("assets: group %q not found", groupName)
	}
	if g.state == stateLoading {
		return nil, fmt.Errorf("assets: group %q is currently loading", groupName)
	}
	if g.state != stateLoaded {
		return nil, fmt.Errorf("assets: group %q is not loaded (state: %s)", groupName, groupStateName(g.state))
	}
	if ctx == nil {
		ctx = m.ctx
	}

	ratio := core.Untracked(m.cx, func() float32 { return m.cx.Env().PixelRatio() })
	atlasScale := m.effectiveAtlasScale()
	jobs := make([]*reloadJob, 0, len(g.specs))
	for _, rawSpec := range g.specs {
		if rawSpec.generated {
			continue
		}
		spec := m.resolveSpec(rawSpec)
		if !g.isSpecLoaded(spec) {
			continue
		}
		jobs = append(jobs, g.planReload(spec, specMatchName, "", ratio, atlasScale, true))
	}
	return m.runReloads(ctx, jobs)
}

type specMatchKind uint8

const (
	specMatchNone specMatchKind = iota
	specMatchName
	specMatchURI
	specMatchImageURI
)

func matchSpec(spec assetSpec, key string, ratio float32) (specMatchKind, string) {
	if key == "" {
		return specMatchNone, ""
	}
	if spec.name == key {
		return specMatchName, ""
	}
	if spec.uri != "" && matchURI(spec.uri, key) {
		return specMatchURI, spec.uri
	}
	if spec.img.URI != "" {
		shown := devimage.Shown(spec.img, ratio)
		if matchURI(shown, key) {
			return specMatchImageURI, shown
		}
		if shown != spec.img.URI && matchURI(spec.img.URI, key) {
			return specMatchImageURI, spec.img.URI
		}
	}
	if spec.sound.URI != "" && matchURI(spec.sound.URI, key) {
		return specMatchURI, spec.sound.URI
	}
	return specMatchNone, ""
}

func matchURI(specURI, key string) bool {
	if specURI == "" || key == "" {
		return false
	}
	normSpec := normalizeURI(specURI)
	normKey := normalizeURI(key)
	if normKey == normSpec {
		return true
	}
	if !strings.HasPrefix(key, "asset:") && !strings.HasPrefix(key, "file://") {
		if normalizeURI("asset:"+strings.TrimPrefix(key, "/")) == normSpec {
			return true
		}
	}
	if !strings.HasPrefix(specURI, "asset:") && !strings.HasPrefix(specURI, "file://") {
		if normalizeURI("asset:"+strings.TrimPrefix(specURI, "/")) == normKey {
			return true
		}
	}
	return false
}

func (g *Group) isSpecLoaded(spec assetSpec) bool {
	switch spec.kind {
	case kindAtlas:
		a, ok := g.atlases[spec.name]
		return ok && a != nil
	case kindSound:
		s, ok := g.sounds[spec.name]
		return ok && s != nil
	case kindImage:
		_, ok := g.images[spec.name]
		return ok
	case kindBytes:
		_, ok := g.bytes[spec.name]
		return ok
	case kindCustom:
		_, ok := g.custom[spec.name]
		return ok
	case kindScene:
		return g.scene != nil && g.scene.sceneLoaded(spec.name)
	case kindSceneDep:
		return g.loadedSpecs[spec.name]
	default:
		return false
	}
}

// reloadJob is one asset Reload, ReloadAsset, or ReloadGroup reloads. planReload fills the plan on the engine goroutine, fetch fills the fetched fields off it, and apply swaps the result in on the engine goroutine.
type reloadJob struct {
	g            *Group
	gen          uint64
	spec         assetSpec
	res          ReloadedAsset
	bulk         bool
	ratio        float32
	inMemoryData bool

	readFn    func(context.Context, string) ([]byte, error)
	dataURI   string
	imgURI    string
	imgOnly   bool
	curImage  core.ImageSource
	sceneTask sceneReloadTask
	// sceneTriggerOnly marks a scene that only rebuilds against assets other reloads swapped in, without re-reading its files.
	sceneTriggerOnly bool

	data        []byte
	img         core.ImageSource
	imgOK       bool
	atlas       *sprite.Atlas
	custom      any
	customBytes int64
	readErr     error
	err         error

	replaced   bool
	asyncSound bool
	ignored    bool
}

func (g *Group) reloadReadAssetFunc() func(context.Context, string) ([]byte, error) {
	if g.m.ReadAsset != nil || g.m.fs != nil {
		return g.readAssetFunc()
	}
	// ReloadAsset and ReloadGroup wait on the engine goroutine while fetch runs
	// off-thread, so they cannot post back to core.Scope.ReadAsset without
	// deadlocking. Read from g.fs when mounted, and refuse "asset:" reads that
	// would require an async Scope.ReadAsset round trip.
	baseRead := func(ctx context.Context, uri string) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if strings.HasPrefix(uri, "asset:") {
			return nil, fmt.Errorf("assets: cannot reload %q from app resources without WithFS or WithReadAsset", uri)
		}
		if p, ok := strings.CutPrefix(uri, "file://"); ok {
			return os.ReadFile(filepath.FromSlash(p))
		}
		return os.ReadFile(uri)
	}
	fsys := g.fs
	if fsys == nil {
		return baseRead
	}
	return func(ctx context.Context, uri string) ([]byte, error) {
		data, err := fsReadAsset(fsys, ctx, uri)
		if err == nil {
			return data, nil
		}
		if errors.Is(err, fs.ErrNotExist) {
			if fallbackData, fallbackErr := baseRead(ctx, uri); fallbackErr == nil {
				return fallbackData, nil
			}
		}
		return nil, err
	}
}

func (g *Group) planReload(spec assetSpec, mode specMatchKind, matchedURI string, ratio, atlasScale float32, bulk bool) *reloadJob {
	readFn := g.reloadReadAssetFunc()
	j := &reloadJob{
		g:      g,
		gen:    g.gen,
		spec:   spec,
		bulk:   bulk,
		ratio:  ratio,
		readFn: readFn,
		res: ReloadedAsset{
			Group: g.name,
			Name:  spec.name,
			Kind:  assetKindName(spec.kind),
			URI:   specURI(spec),
		},
	}
	switch spec.kind {
	case kindSound:
		if spec.sound.URI == "" {
			j.res.Skipped = SkippedNoFile
			return j
		}
		j.dataURI = spec.sound.URI
	case kindAtlas:
		j.curImage = g.atlases[spec.name].Image
		if mode == specMatchImageURI {
			j.imgOnly = true
			j.planImage(matchedURI)
			return j
		}
		j.dataURI = g.atlasURIs[spec.name]
		if j.dataURI == "" {
			j.dataURI = spec.uri
		}
		if mode == specMatchName && spec.img.URI != "" {
			j.imgURI = devimage.Shown(spec.img, ratio)
		}
	case kindImage:
		j.planImage(matchedURI)
	case kindBytes, kindCustom:
		j.dataURI = spec.uri
	case kindScene:
		if g.scene != nil {
			j.sceneTask = g.scene.planSceneReload(spec, readFn, atlasScale, "", nil, "", true, bulk, true, nil)
		}
	}
	return j
}

func (j *reloadJob) planImage(matchedURI string) {
	if j.spec.img.URI == "" {
		j.res.Skipped = SkippedNoFile
		return
	}
	shown := devimage.Shown(j.spec.img, j.ratio)
	target := matchedURI
	if target == "" {
		target = shown
	}
	j.res.URI = target
	if normalizeURI(target) != normalizeURI(shown) {
		j.res.Skipped = SkippedDensity
		return
	}
	j.imgURI = target
}

// fetch reads and parses the job's files. It runs off the engine goroutine and touches only the job.
func (j *reloadJob) fetch(ctx context.Context) {
	if j.res.Skipped != "" {
		return
	}
	if j.sceneTask != nil {
		j.sceneTask.fetch(ctx)
		return
	}
	same := func(a, b string) bool { return normalizeURI(a) == normalizeURI(b) }
	name := j.spec.name
	if j.imgURI != "" {
		data, err := j.readFn(ctx, j.imgURI)
		switch {
		case err == nil && len(data) > 0:
			j.img, j.imgOK = devimage.Reloaded(j.spec.img, j.imgURI, data, j.ratio, same)
		case j.imgOnly || j.spec.kind == kindImage:
			if err == nil {
				err = errors.New("file is empty")
			}
			j.readErr = err
			j.err = fmt.Errorf("assets: %s %q: read %q: %w", assetKindName(j.spec.kind), name, j.imgURI, err)
			return
		}
	}
	var data []byte
	if j.inMemoryData {
		data = j.data
	} else {
		if j.dataURI == "" {
			return
		}
		var err error
		data, err = j.readFn(ctx, j.dataURI)
		if err != nil {
			j.readErr = err
			j.err = fmt.Errorf("assets: %s %q: read %q: %w", assetKindName(j.spec.kind), name, j.dataURI, err)
			return
		}
		j.data = data
	}
	switch j.spec.kind {
	case kindAtlas:
		img := j.curImage
		if j.imgOK {
			img = j.img
		}
		atlas, err := sprite.LoadAtlas(img, data)
		if err != nil {
			j.err = fmt.Errorf("assets: atlas %q: %w", name, loaderr.WithFile(err, j.dataURI))
			return
		}
		j.atlas = atlas
	case kindSound:
		if len(data) == 0 {
			j.err = fmt.Errorf("assets: sound %q: file is empty", name)
			return
		}
	case kindCustom:
		if j.spec.steppedLoader != nil {
			// SteppedLoader is documented to run on the engine goroutine (e.g.
			// render3d.StartLoadKTX2), so apply() drives it there after fetch.
			return
		}
		var (
			val any = data
			err error
		)
		switch {
		case j.spec.sizedLoader != nil:
			val, j.customBytes, err = j.spec.sizedLoader(ctx, data)
		case j.spec.loader != nil:
			val, err = j.spec.loader(ctx, data)
		}
		if err != nil {
			j.err = fmt.Errorf("assets: custom %q: %w", name, err)
			return
		}
		j.custom = val
	}
}

// releaseUnused releases a custom or scene value the job loaded but did not apply.
func (j *reloadJob) releaseUnused(m *Manager) {
	if j.sceneTask != nil {
		j.sceneTask.releaseUnused(m)
	}
	if j.custom == nil || j.spec.release == nil {
		return
	}
	v, release := j.custom, j.spec.release
	j.custom = nil
	done := func() { release(v) }
	m.postWithCleanup(done, done)
}

// runReloads fetches every job off the engine goroutine, waits for the fetches or for ctx, and applies the results on the engine goroutine.
func (m *Manager) runReloads(ctx context.Context, jobs []*reloadJob) ([]ReloadedAsset, error) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, j := range jobs {
			if ctx.Err() != nil {
				return
			}
			j.fetch(ctx)
		}
	}()
	// Waits on the engine goroutine instead of posting the apply back, because an automation tool handler can only answer synchronously (nsgo-dev/nsgo#2342).
	select {
	case <-done:
	case <-ctx.Done():
		go func() {
			<-done
			for _, j := range jobs {
				j.releaseUnused(m)
			}
		}()
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		for _, j := range jobs {
			j.releaseUnused(m)
		}
		return nil, err
	}

	var (
		errs             []error
		replaced         bool
		replacedExplicit = map[explicitAssetKey]bool{}
	)
	// Apply non-scene jobs first so dependent scenes see freshly updated atlases, images, and bytes.
	for _, j := range jobs {
		if j.spec.kind == kindScene {
			continue
		}
		if j.apply(ctx, m, replacedExplicit) {
			replaced = true
			replacedExplicit[explicitAssetKey{group: j.g.name, name: j.spec.name}] = true
		}
	}
	// Scenes that re-read their files apply before scenes that only rebuild against assets another scene's reload replaced.
	for _, triggerOnly := range []bool{false, true} {
		for _, j := range jobs {
			if j.spec.kind != kindScene || j.sceneTriggerOnly != triggerOnly {
				continue
			}
			if j.apply(ctx, m, replacedExplicit) {
				replaced = true
			}
		}
	}

	results := make([]ReloadedAsset, 0, len(jobs))
	for _, j := range jobs {
		if j.ignored {
			continue
		}
		if j.res.Err != nil {
			errs = append(errs, j.res.Err)
		}
		results = append(results, j.res)
	}
	if replaced {
		m.revision.Set(m.revision.GetUntracked() + 1)
	}
	return results, errors.Join(errs...)
}

func (m *Manager) runSteppedReload(ctx context.Context, spec assetSpec, data []byte) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("assets: custom %q: %w", spec.name, err)
	}
	s, err := spec.steppedLoader(ctx, data)
	if err != nil {
		return nil, fmt.Errorf("assets: custom %q: %w", spec.name, err)
	}
	if s == nil {
		return nil, fmt.Errorf("assets: custom %q: stepped loader returned nil stepper", spec.name)
	}
	budget := m.effectiveStepBudget()
	for !s.Step(budget) {
		if err := ctx.Err(); err != nil {
			if c, ok := s.(interface{ Close() error }); ok {
				_ = c.Close()
			}
			return nil, fmt.Errorf("assets: custom %q: %w", spec.name, err)
		}
	}
	val, err := s.Result()
	if err != nil {
		if c, ok := s.(interface{ Close() error }); ok {
			_ = c.Close()
		}
		return nil, fmt.Errorf("assets: custom %q: %w", spec.name, err)
	}
	return val, nil
}

// apply swaps the fetched result in on the engine goroutine and reports whether it replaced the asset synchronously.
func (j *reloadJob) apply(ctx context.Context, m *Manager, replacedExplicit map[explicitAssetKey]bool) bool {
	g, spec := j.g, j.spec
	defer func() {
		if !j.ignored {
			j.res.Bytes, j.res.Frames = g.reloadedSize(spec)
		}
	}()
	if j.res.Skipped != "" {
		return false
	}
	if m.isDisposed() || g.gen != j.gen || g.state != stateLoaded || !g.isSpecLoaded(spec) {
		j.releaseUnused(m)
		j.res.Err = fmt.Errorf("assets: %s %q: group %q changed during the reload", j.res.Kind, spec.name, g.name)
		return false
	}
	if j.err != nil {
		if j.bulk && (spec.kind == kindImage || spec.kind == kindSound) && (errors.Is(j.readErr, fs.ErrNotExist) || errors.Is(j.readErr, core.ErrAssetNotFound)) {
			j.res.Skipped = SkippedNoFile
			return false
		}
		j.res.Err = j.err
		return false
	}
	if g.rawBytes == nil {
		g.rawBytes = map[string]int64{}
	}
	switch spec.kind {
	case kindAtlas:
		cur := g.atlases[spec.name]
		if j.imgOnly {
			if !j.imgOK {
				j.res.Skipped = SkippedDensity
				return false
			}
			cur.Image = j.img
			m.trackReloadedMemory(g, spec)
			j.replaced = true
			return true
		}
		*cur = *j.atlas
		g.rawBytes[spec.name] = int64(len(j.data))
	case kindImage:
		if !j.imgOK {
			j.res.Skipped = SkippedDensity
			return false
		}
		g.images[spec.name] = j.img
		g.rawBytes[spec.name] = int64(len(j.img.Data))
	case kindBytes:
		g.dropSharedHandle(spec.name)
		g.bytes[spec.name] = j.data
	case kindSound:
		g.startSoundReload(spec.name, j.data, "")
		j.asyncSound = true
		return false
	case kindCustom:
		val := j.custom
		if spec.steppedLoader != nil {
			var err error
			val, err = m.runSteppedReload(ctx, spec, j.data)
			if err != nil {
				j.res.Err = err
				return false
			}
			if m.isDisposed() || g.gen != j.gen || g.state != stateLoaded || !g.isSpecLoaded(spec) {
				if spec.release != nil && val != nil {
					spec.release(val)
				}
				j.res.Err = fmt.Errorf("assets: %s %q: group %q changed during the reload", j.res.Kind, spec.name, g.name)
				return false
			}
		}
		old := g.custom[spec.name]
		g.custom[spec.name] = customEntry{value: val, release: spec.release}
		g.rawBytes[spec.name] = int64(len(j.data))
		j.custom = nil
		m.trackCustomMemory(g, spec, val, int64(len(j.data)), j.customBytes, spec.sizedLoader != nil)
		if old.release != nil && old.value != nil {
			old.release(old.value)
		}
		j.replaced = true
		return true
	case kindScene:
		if j.sceneTask == nil {
			return false
		}
		replaced, asyncSound, ignored, err := j.sceneTask.apply(m, replacedExplicit)
		j.ignored = ignored
		j.asyncSound = asyncSound
		if err != nil {
			j.res.Err = err
			return false
		}
		j.replaced = replaced
		return replaced
	default:
		return false
	}
	m.trackReloadedMemory(g, spec)
	j.replaced = true
	return true
}

// reloadedSize reports the estimated bytes and atlas frame count of a loaded asset.
func (g *Group) reloadedSize(spec assetSpec) (int64, int) {
	switch spec.kind {
	case kindAtlas:
		if a := g.atlases[spec.name]; a != nil {
			return EstimateAtlasBytes(a, g.rawBytes[spec.name]), len(a.Frames)
		}
	case kindImage:
		return estimateImageBytes(g.images[spec.name]), 0
	case kindBytes:
		return int64(len(g.bytes[spec.name])), 0
	case kindCustom:
		return estimateCustomBytes(g.custom[spec.name].value, g.rawBytes[spec.name]), 0
	case kindSound:
		return g.assetStats(spec).Bytes, 0
	case kindScene, kindSceneDep:
		return g.rawBytes[spec.name], 0
	}
	return 0, 0
}
