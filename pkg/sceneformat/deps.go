package sceneformat

import (
	"cmp"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// Dependency kind values reported in Dependency.Kind.
const (
	DependencyAtlas       = "atlas"
	DependencyImage       = "image"
	DependencyTilemap     = "tilemap"
	DependencyTileset     = "tileset"
	DependencyMaterial    = "material"
	DependencyParticles   = "particles"
	DependencyParticles3D = "particles3d"
	DependencyEffect      = "effect"
	DependencyScene       = "scene"
	DependencyModel       = "model"
	DependencySound       = "sound"
	DependencySkeleton    = "skeleton"
	DependencyScript      = "script"
	// DependencyChunks is the directory a streamed tilemap (TilemapDoc.Chunks) reads its chunk files from, one folder per tile layer, which a game streams in as it runs rather than loading up front.
	DependencyChunks = "chunks"
)

// Dependency is one resource a scene depends on, directly or through scenes it instances or inherits.
type Dependency struct {
	// Kind identifies the dependency kind: "atlas", "image", "tilemap", "tileset", "chunks", "material", "particles" (a 2D emitter file), "particles3d" (a 3D emitter file), "effect" (a particle effect file), "scene", "model", "sound", "skeleton", or "script".
	Kind string `json:"kind"`
	// Path is the slash-separated path relative to the project root, or for an atlas, the atlas name written in the scene.
	Path string `json:"path"`
}

// recordingSceneResolver wraps a SceneResolver and records every scene path requested during Resolve.
type recordingSceneResolver struct {
	inner SceneResolver
	seen  map[string]struct{}
	paths []string
}

func (r *recordingSceneResolver) Scene(p string) (*SceneDoc, error) {
	if r.inner == nil {
		return nil, fmt.Errorf("sceneformat: scene %q requires a SceneResolver", p)
	}
	doc, err := r.inner.Scene(p)
	if err != nil {
		return nil, err
	}
	if _, ok := r.seen[p]; !ok {
		r.seen[p] = struct{}{}
		r.paths = append(r.paths, p)
	}
	return doc, nil
}

// Dependencies validates and resolves doc (loading any instanced or inherited scenes through scenes), collects every resource the resolved scene depends on, and returns them deduplicated and sorted by Kind then Path.
//
// When scenes also implements FileResolver (such as FSAssets or project.Resolver), Dependencies also reads referenced YAML tilesets (*.tileset.yaml), Tiled maps (.tmj, .tmx), LDtk projects (.ldtk), shared material files (*.material.yaml), and particle effect files to report the tilesets, atlases, images, and 2D and 3D emitter files they use.
func Dependencies(doc *SceneDoc, scenes SceneResolver) ([]Dependency, error) {
	resolved, deps, err := resolveWithDependencies(doc, scenes)
	if err != nil {
		return nil, err
	}
	_ = resolved
	return deps, nil
}

// resolveWithDependencies resolves doc once and returns both the resolved SceneDoc and its
// sorted, deduplicated dependency list.
func resolveWithDependencies(doc *SceneDoc, scenes SceneResolver) (*SceneDoc, []Dependency, error) {
	var rec *recordingSceneResolver
	var resolveInput SceneResolver
	if scenes != nil {
		rec = &recordingSceneResolver{
			inner: scenes,
			seen:  make(map[string]struct{}),
		}
		resolveInput = rec
	}

	resolved, err := Resolve(doc, resolveInput)
	if err != nil {
		return nil, nil, err
	}

	seen := make(map[Dependency]struct{})
	var out []Dependency
	add := func(kind, p string) {
		if kind == "" || p == "" {
			return
		}
		d := Dependency{Kind: kind, Path: p}
		if _, ok := seen[d]; ok {
			return
		}
		seen[d] = struct{}{}
		out = append(out, d)
	}

	if rec != nil {
		for _, p := range rec.paths {
			add(DependencyScene, p)
		}
	}

	fr, hasFiles := scenes.(FileResolver)
	readTilesets := make(map[string]bool)
	readMaterials := make(map[string]bool)
	readEffects := make(map[string]bool)

	if resolved.Environment != nil && resolved.Environment.Sky != nil && resolved.Environment.Sky.HDR != "" {
		add(DependencyImage, resolved.Environment.Sky.HDR)
	}

	for li := range resolved.Layers {
		ld := &resolved.Layers[li]
		if ld.Tilemap != nil {
			tm := ld.Tilemap
			if tm.IsRef() {
				tm = resolved.Tilemaps[tm.Ref]
			}
			if tm != nil {
				if err := collectTilemapDeps(tm, scenes, fr, hasFiles, readTilesets, add); err != nil {
					return nil, nil, fmt.Errorf("sceneformat: layer %q tilemap: %w", ld.Name, err)
				}
			}
		}

		var objErr error
		WalkObjects(ld.Objects, func(o, _ *ObjectDoc) bool {
			if err := collectObjectDeps(o, fr, hasFiles, readMaterials, readEffects, add); err != nil {
				objErr = objectErr(ld.Name, o.ID, err)
				return false
			}
			return true
		})
		if objErr != nil {
			return nil, nil, objErr
		}
	}

	slices.SortFunc(out, func(a, b Dependency) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Path, b.Path))
	})
	return resolved, out, nil
}

func joinProjectRelPath(dir, ref string) (string, error) {
	if ref == "" {
		return "", nil
	}
	if strings.ContainsRune(ref, '\\') || path.IsAbs(ref) {
		return "", fmt.Errorf("invalid relative path %q", ref)
	}
	joined := path.Join(dir, ref)
	if !fs.ValidPath(joined) {
		return "", fmt.Errorf("path %q leads outside project root", ref)
	}
	return joined, nil
}

func collectTilemapDeps(
	tm *TilemapDoc,
	scenes SceneResolver,
	fr FileResolver,
	hasFiles bool,
	readTilesets map[string]bool,
	add func(kind, p string),
) error {
	if tm.IsExternal() {
		add(DependencyTilemap, tm.Source)
		if !hasFiles {
			return nil
		}
		ext := strings.ToLower(pathExt(tm.Source))
		if ext != ".tmj" && ext != ".tmx" && ext != ".ldtk" {
			return nil
		}
		data, err := fr.ReadFile(tm.Source)
		if err != nil {
			return fmt.Errorf("read %q: %w", tm.Source, err)
		}
		dir := path.Dir(tm.Source)
		if ext == ".ldtk" {
			var opts tilemap.LDtkOptions
			if lr, ok := scenes.(LDtkOptionsResolver); ok {
				opts = lr.LDtkOptions()
			}
			var pathErr error
			opts.ResolveImage = func(rel string) core.ImageSource {
				p, perr := joinProjectRelPath(dir, rel)
				if perr != nil {
					if pathErr == nil {
						pathErr = perr
					}
					return core.ImageSource{}
				}
				add(DependencyImage, p)
				return core.ImageSource{URI: p}
			}
			prevLoadExternal := opts.LoadExternalLevel
			opts.LoadExternalLevel = func(rel string) ([]byte, error) {
				p, perr := joinProjectRelPath(dir, rel)
				if perr != nil {
					return nil, perr
				}
				add(DependencyTilemap, p)
				if prevLoadExternal != nil {
					return prevLoadExternal(rel)
				}
				return fr.ReadFile(p)
			}
			if _, err := tilemap.LoadLDtkWith(data, tm.Level, opts); err != nil {
				return withMapFile(err, tm.Source)
			}
			if pathErr != nil {
				return loaderr.WithFile(pathErr, tm.Source)
			}
			return nil
		}
		_, err = tilemap.LoadTiled(data, tilemap.TilesetLoader{
			LoadTileset: func(source string) ([]byte, error) {
				p, perr := joinProjectRelPath(dir, source)
				if perr != nil {
					return nil, perr
				}
				add(DependencyTileset, p)
				return fr.ReadFile(p)
			},
			LoadTemplate: func(source string) ([]byte, error) {
				p, perr := joinProjectRelPath(dir, source)
				if perr != nil {
					return nil, perr
				}
				add(DependencyTilemap, p)
				return fr.ReadFile(p)
			},
			LoadImage: func(p string) (core.ImageSource, error) {
				joined, perr := joinProjectRelPath(dir, p)
				if perr != nil {
					return core.ImageSource{}, perr
				}
				add(DependencyImage, joined)
				return core.ImageSource{URI: joined}, nil
			},
		})
		if err != nil {
			return withMapFile(err, tm.Source)
		}
		return nil
	}

	if tm.IsStreamed() {
		add(DependencyChunks, tm.Chunks.Dir)
	}
	if tm.HasTilesetFile() {
		add(DependencyTileset, tm.TilesetFile)
		if !hasFiles || readTilesets[tm.TilesetFile] {
			return nil
		}
		readTilesets[tm.TilesetFile] = true
		data, err := fr.ReadFile(tm.TilesetFile)
		if err != nil {
			return fmt.Errorf("read tileset %q: %w", tm.TilesetFile, err)
		}
		ts, err := tilemap.ParseTileset(data)
		if err != nil {
			return loaderr.WithFile(err, tm.TilesetFile)
		}
		if ts.Image != "" {
			add(DependencyImage, ts.Image)
		}
		if ts.Atlas != "" {
			add(DependencyAtlas, ts.Atlas)
		}
		for _, st := range ts.Scenes {
			if st.Scene != "" {
				add(DependencyScene, st.Scene)
			}
		}
		return nil
	}

	if tm.Tileset != "" {
		add(DependencyAtlas, tm.Tileset)
	}
	return nil
}

func collectObjectDeps(
	o *ObjectDoc,
	fr FileResolver,
	hasFiles bool,
	readMaterials map[string]bool,
	readEffects map[string]bool,
	add func(kind, p string),
) error {
	if o.Sprite != nil && o.Sprite.Atlas != "" {
		add(DependencyAtlas, o.Sprite.Atlas)
	}
	if o.Material != "" {
		add(DependencyMaterial, o.Material)
		if hasFiles && !readMaterials[o.Material] {
			readMaterials[o.Material] = true
			data, err := fr.ReadFile(o.Material)
			if err != nil {
				return fmt.Errorf("read material %q: %w", o.Material, err)
			}
			mat, err := resource.ParseAs[*resource.Material](data)
			if err != nil {
				return loaderr.WithFile(err, o.Material)
			}
			collectMaterialImageDeps(mat, add)
		}
	}
	if o.Particles != nil {
		if o.Particles.File != "" {
			add(DependencyParticles, o.Particles.File)
		}
		if o.Particles.Atlas != "" {
			add(DependencyAtlas, o.Particles.Atlas)
		}
		if o.Particles.Effect != "" {
			add(DependencyEffect, o.Particles.Effect)
			if hasFiles && !readEffects[o.Particles.Effect] {
				readEffects[o.Particles.Effect] = true
				if err := collectEffectDeps(o.Particles.Effect, fr, add); err != nil {
					return err
				}
			}
		}
	}
	if o.Particles3D != nil {
		if o.Particles3D.File != "" {
			add(DependencyParticles3D, o.Particles3D.File)
		}
		if o.Particles3D.Effect != "" {
			add(DependencyEffect, o.Particles3D.Effect)
			if hasFiles && !readEffects[o.Particles3D.Effect] {
				readEffects[o.Particles3D.Effect] = true
				if err := collectEffectDeps(o.Particles3D.Effect, fr, add); err != nil {
					return err
				}
			}
		}
	}
	if o.Model != "" {
		add(DependencyModel, o.Model)
	}
	if o.CSG != nil && o.CSG.Mesh != "" {
		add(DependencyModel, o.CSG.Mesh)
	}
	if o.Occluder != nil && o.Occluder.Model != "" {
		add(DependencyModel, o.Occluder.Model)
	}
	if o.Sound != nil && o.Sound.Sound != "" {
		add(DependencySound, o.Sound.Sound)
	}
	if o.Script != nil && o.Script.Path != "" {
		add(DependencyScript, o.Script.Path)
	}
	if raw, has := o.Components[ScriptComponentName]; has {
		spec, err := resolveScriptComponent(o.ID, raw)
		if err != nil {
			return err
		}
		if spec.Path != "" {
			add(DependencyScript, spec.Path)
		}
	}
	if raw, has := o.Components[SoundComponentName]; has {
		spec, err := resolveSoundComponent(o.ID, raw)
		if err != nil {
			return err
		}
		if spec.Sound != "" {
			add(DependencySound, spec.Sound)
		}
	}
	if o.Decal != nil {
		if o.Decal.Texture != "" {
			add(DependencyImage, o.Decal.Texture)
		}
		if o.Decal.Normal != "" {
			add(DependencyImage, o.Decal.Normal)
		}
	}
	if o.Fur != nil {
		if o.Fur.DensityMap.Image != "" {
			add(DependencyImage, o.Fur.DensityMap.Image)
		}
		if o.Fur.LengthMap.Image != "" {
			add(DependencyImage, o.Fur.LengthMap.Image)
		}
	}
	if o.Sprite3D != nil && o.Sprite3D.Texture != "" {
		add(DependencyImage, o.Sprite3D.Texture)
	}
	if o.ReflectionProbe != nil && o.ReflectionProbe.Cubemap != "" {
		add(DependencyImage, o.ReflectionProbe.Cubemap)
	}
	if raw, has := o.Components[SkeletalComponentName]; has {
		spec, err := resolveSkeletalComponent(o.ID, raw)
		if err != nil {
			return err
		}
		if spec.rig != "" {
			add(DependencySkeleton, spec.rig)
		}
		if spec.atlas != "" {
			add(DependencyAtlas, spec.atlas)
		}
	}
	if raw, has := o.Components[Line2DComponentName]; has {
		res, err := resolveMesh2DComponent(o.ID, Line2DComponentName, raw)
		if err != nil {
			return err
		}
		if tex := res["texture"].(string); tex != "" {
			add(DependencyImage, tex)
		}
	}
	if raw, has := o.Components[Polygon2DComponentName]; has {
		res, err := resolveMesh2DComponent(o.ID, Polygon2DComponentName, raw)
		if err != nil {
			return err
		}
		if tex := res["texture"].(string); tex != "" {
			add(DependencyImage, tex)
		}
	}
	if raw, has := o.Components[TilingSpriteComponentName]; has {
		res, _, err := resolveSpriteComponent(o.ID, TilingSpriteComponentName, raw)
		if err != nil {
			return err
		}
		if img := res["image"].(string); img != "" {
			add(DependencyImage, img)
		}
		if atl := res["atlas"].(string); atl != "" {
			add(DependencyAtlas, atl)
		}
	}
	if raw, has := o.Components[NineSliceComponentName]; has {
		res, _, err := resolveSpriteComponent(o.ID, NineSliceComponentName, raw)
		if err != nil {
			return err
		}
		if img := res["image"].(string); img != "" {
			add(DependencyImage, img)
		}
		if atl := res["atlas"].(string); atl != "" {
			add(DependencyAtlas, atl)
		}
	}
	if raw, has := o.Components[Light2DComponentName]; has {
		res, err := resolveLights2DComponent(o.ID, Light2DComponentName, raw)
		if err != nil {
			return err
		}
		if tex := res["texture"].(string); tex != "" {
			add(DependencyImage, tex)
		}
	}
	return nil
}

// collectEffectDeps reads the effect file at p and reports the emitter files it names, which Build loads through the same 2D and 3D particle loaders as particles.file and particles3d.file.
func collectEffectDeps(p string, fr FileResolver, add func(kind, p string)) error {
	data, err := fr.ReadFile(p)
	if err != nil {
		return fmt.Errorf("read effect %q: %w", p, err)
	}
	eff, err := particles.UnmarshalEffectYAML(data)
	if err != nil {
		return loaderr.WithFile(err, p)
	}
	for _, em := range eff.Emitters {
		if em.File != "" {
			add(DependencyParticles, em.File)
		}
	}
	for _, em := range eff.Emitters3D {
		if em.File != "" {
			add(DependencyParticles3D, em.File)
		}
	}
	return nil
}

func collectMaterialImageDeps(mat *resource.Material, add func(kind, p string)) {
	if mat == nil {
		return
	}
	if mat.Texture != "" {
		add(DependencyImage, mat.Texture)
	}
	if mat.NormalMap != nil && mat.NormalMap.Texture != "" {
		add(DependencyImage, mat.NormalMap.Texture)
	}
	if mat.ORMMap != "" {
		add(DependencyImage, mat.ORMMap)
	}
	if mat.MetallicMap != "" {
		add(DependencyImage, mat.MetallicMap)
	}
	if mat.RoughnessMap != "" {
		add(DependencyImage, mat.RoughnessMap)
	}
	if mat.EmissiveMap != nil && mat.EmissiveMap.Texture != "" {
		add(DependencyImage, mat.EmissiveMap.Texture)
	}
	if mat.HeightMap != nil && mat.HeightMap.Texture != "" {
		add(DependencyImage, mat.HeightMap.Texture)
	}
	if mat.TintMask != nil && mat.TintMask.Texture != "" {
		add(DependencyImage, mat.TintMask.Texture)
	}
	if mat.Displacement != nil && mat.Displacement.Texture != "" {
		add(DependencyImage, mat.Displacement.Texture)
	}
	if mat.Outline != nil && mat.Outline.WidthMap.Texture != "" {
		add(DependencyImage, mat.Outline.WidthMap.Texture)
	}
	if mat.Toon.FaceShadow != nil && mat.Toon.FaceShadow.Texture != "" {
		add(DependencyImage, mat.Toon.FaceShadow.Texture)
	}
	if mat.Toon.Ramp != "" {
		add(DependencyImage, mat.Toon.Ramp)
	}
	layerMaps := []*resource.TextureMap{mat.ClearcoatMap, mat.ClearcoatRoughnessMap, mat.TransmissionMap}
	if mat.Sheen != nil {
		layerMaps = append(layerMaps, mat.Sheen.ColorMap, mat.Sheen.RoughnessMap)
	}
	for _, tm := range layerMaps {
		if tm != nil && tm.Texture != "" {
			add(DependencyImage, tm.Texture)
		}
	}
	for _, tex := range mat.Params.Textures {
		if tex.Path != "" {
			add(DependencyImage, tex.Path)
		}
	}
}
