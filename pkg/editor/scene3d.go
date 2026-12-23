package editor

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/fnv"
	"image"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// scene3DState is the open scene built in 3D with package scenemodel, which the 3D viewport draws on the GPU and picks by geometry. It is built on first use after the scene's look changes (an object's mesh, model, material, instanced scene or overrides, its layers, or the project's files) and otherwise kept: a transform, a hidden object, a clip's pose or a running game moves the built nodes in place (sync3D), so a gizmo drag rebuilds no mesh.
type scene3DState struct {
	// world holds the built node tree; built is what scenemodel.Build made in it, nil before the first build and after a failed one, whose error is err.
	world *scene3d.Scene
	built *scenemodel.Built
	err   error
	// gen counts the builds, so the GPU renderer knows when to upload the geometry again.
	gen uint64
	// stale says the scene may have changed its look since the last build (Rebuild sets it); doc, key, assetsRev, scenesRev, importRev, materialRev, materialLibRev, modelResolver and projectPath are what the last build was made from.
	stale          bool
	doc            *sceneformat.SceneDoc
	key            uint64
	assetsRev      uint64
	scenesRev      uint64
	subLevelsRev   uint64
	importRev      uint64
	materialRev    uint64
	materialLibRev uint64
	modelResolver  scenemodel.ModelResolver
	projectPath    string
	filesRoot      string
	// files loads models, material files and images from the open project's files (or the open scene file's directory when standalone).
	files *scenemodel.Assets
	// bounds holds the bounds of each object's own geometry in its node's space, before its transform; an object without geometry has none.
	bounds map[string]math3d.AABB
	// edges holds the distinct edges of each mesh of the build by MeshID, for the wireframe overlay, made on first use.
	edges map[uint32][][2]uint32
}

// scene3DAssets resolves what scenemodel.Build loads: the editor's ModelResolver or Resolver when they can, and the open project's files otherwise.
type scene3DAssets struct {
	models   scenemodel.ModelResolver
	resolver sceneformat.AssetResolver
	files    *scenemodel.Assets
}

// errNoProjectFiles is why a model, material file or image cannot load without a project open and a Resolver that loads it.
var errNoProjectFiles = errors.New("editor: no project is open to load it from, and the Resolver does not load it")

// Model loads the glTF model at path through ModelResolver or Resolver when it is a scenemodel.ModelResolver, and from the project's files otherwise.
func (a scene3DAssets) Model(path string) (*gltf.Document, error) {
	if a.models != nil {
		return a.models.Model(path)
	}
	if r, ok := a.resolver.(scenemodel.ModelResolver); ok {
		return r.Model(path)
	}
	if a.files == nil {
		return nil, errNoProjectFiles
	}
	return a.files.Model(path)
}

// Material loads the material file at path through ModelResolver or Resolver when it is a sceneformat.MaterialResolver, and from the project's files otherwise.
func (a scene3DAssets) Material(path string) (*resource.Material, error) {
	if r, ok := a.models.(sceneformat.MaterialResolver); ok {
		return r.Material(path)
	}
	if r, ok := a.resolver.(sceneformat.MaterialResolver); ok {
		return r.Material(path)
	}
	if a.files == nil {
		return nil, errNoProjectFiles
	}
	return a.files.Material(path)
}

// Image loads the image at path through ModelResolver or Resolver when it is a scenemodel.ImageResolver, and from the project's files otherwise.
func (a scene3DAssets) Image(path string) (image.Image, error) {
	if r, ok := a.models.(scenemodel.ImageResolver); ok {
		return r.Image(path)
	}
	if r, ok := a.resolver.(scenemodel.ImageResolver); ok {
		return r.Image(path)
	}
	if a.files == nil {
		return nil, errNoProjectFiles
	}
	return a.files.Image(path)
}

// KTX2 loads the KTX2 texture bytes at path through ModelResolver or Resolver when it is a scenemodel.KTX2Resolver, and from the project's files otherwise.
func (a scene3DAssets) KTX2(path string) ([]byte, error) {
	if r, ok := a.models.(scenemodel.KTX2Resolver); ok {
		return r.KTX2(path)
	}
	if r, ok := a.resolver.(scenemodel.KTX2Resolver); ok {
		return r.KTX2(path)
	}
	if a.files == nil {
		return nil, errNoProjectFiles
	}
	return a.files.KTX2(path)
}

// GridMap loads the 3D grid map at path through ModelResolver or Resolver when it is a scenemodel.GridMapResolver, and from the project's files otherwise.
func (a scene3DAssets) GridMap(path string) (*world3d.GridMapDoc, error) {
	if r, ok := a.models.(scenemodel.GridMapResolver); ok {
		return r.GridMap(path)
	}
	if r, ok := a.resolver.(scenemodel.GridMapResolver); ok {
		return r.GridMap(path)
	}
	if a.files == nil {
		return nil, errNoProjectFiles
	}
	return a.files.GridMap(path)
}

// TerrainAsset loads the 3D terrain at path through ModelResolver or Resolver when it is a scenemodel.TerrainResolver, and from the project's files otherwise.
func (a scene3DAssets) TerrainAsset(path string) (*scenemodel.TerrainAsset, error) {
	if r, ok := a.models.(scenemodel.TerrainResolver); ok {
		return r.TerrainAsset(path)
	}
	if r, ok := a.resolver.(scenemodel.TerrainResolver); ok {
		return r.TerrainAsset(path)
	}
	if a.files == nil {
		return nil, errNoProjectFiles
	}
	return a.files.TerrainAsset(path)
}

// Terrain loads the heightmap of the 3D terrain at path, satisfying sceneformat.TerrainResolver.
func (a scene3DAssets) Terrain(path string) (*world3d.Heightmap, error) {
	if r, ok := a.models.(sceneformat.TerrainResolver); ok {
		return r.Terrain(path)
	}
	if r, ok := a.resolver.(sceneformat.TerrainResolver); ok {
		return r.Terrain(path)
	}
	if a.files == nil {
		return nil, errNoProjectFiles
	}
	return a.files.Terrain(path)
}

// ImportSettings loads the *.import.yaml sidecar beside modelPath through ModelResolver or Resolver when it is a scenemodel.ImportSettingsResolver, and from the project's files otherwise.
func (a scene3DAssets) ImportSettings(modelPath string) (*importsettings.File, error) {
	if r, ok := a.models.(scenemodel.ImportSettingsResolver); ok {
		return r.ImportSettings(modelPath)
	}
	if r, ok := a.resolver.(scenemodel.ImportSettingsResolver); ok {
		return r.ImportSettings(modelPath)
	}
	if a.files == nil {
		return nil, nil
	}
	return a.files.ImportSettings(modelPath)
}

// HDR loads the Radiance HDR image at path through ModelResolver or Resolver when it is a scenemodel.HDRResolver, and from the project's files otherwise.
func (a scene3DAssets) HDR(path string) (*render3d.HDRImage, error) {
	if r, ok := a.models.(scenemodel.HDRResolver); ok {
		return r.HDR(path)
	}
	if r, ok := a.resolver.(scenemodel.HDRResolver); ok {
		return r.HDR(path)
	}
	if a.files == nil {
		return nil, errNoProjectFiles
	}
	return a.files.HDR(path)
}

// LightProbeGrid loads the baked light probe grid YAML at path through ModelResolver or Resolver when it is a scenemodel.LightProbeGridResolver, and from the project's files otherwise.
func (a scene3DAssets) LightProbeGrid(path string) (*render3d.LightProbeGrid, error) {
	if r, ok := a.models.(scenemodel.LightProbeGridResolver); ok {
		return r.LightProbeGrid(path)
	}
	if r, ok := a.resolver.(scenemodel.LightProbeGridResolver); ok {
		return r.LightProbeGrid(path)
	}
	if a.files == nil {
		return nil, errNoProjectFiles
	}
	return a.files.LightProbeGrid(path)
}

// Particles3D loads the 3D particle emitter definition at path through ModelResolver or Resolver when it is a scenemodel.Particles3DResolver, and from the project's files otherwise.
func (a scene3DAssets) Particles3D(path string) (particles.Emitter3DConfig, error) {
	if r, ok := a.models.(scenemodel.Particles3DResolver); ok {
		return r.Particles3D(path)
	}
	if r, ok := a.resolver.(scenemodel.Particles3DResolver); ok {
		return r.Particles3D(path)
	}
	if a.files == nil {
		return particles.Emitter3DConfig{}, errNoProjectFiles
	}
	return a.files.Particles3D(path)
}

// Effect loads the composite particle effect definition at path through ModelResolver or Resolver when it is a scenemodel.EffectResolver, and from the project's files otherwise.
func (a scene3DAssets) Effect(path string) (*particles.Effect, error) {
	if r, ok := a.models.(scenemodel.EffectResolver); ok {
		return r.Effect(path)
	}
	if r, ok := a.resolver.(scenemodel.EffectResolver); ok {
		return r.Effect(path)
	}
	if a.files == nil {
		return nil, errNoProjectFiles
	}
	return a.files.Effect(path)
}

// LUT loads a color lookup table (.cube or 2D strip) at path through ModelResolver or Resolver when it is a scenemodel.LUTResolver, and from the project's files otherwise.
func (a scene3DAssets) LUT(path string) (*image.NRGBA, error) {
	if r, ok := a.models.(scenemodel.LUTResolver); ok {
		return r.LUT(path)
	}
	if r, ok := a.resolver.(scenemodel.LUTResolver); ok {
		return r.LUT(path)
	}
	if a.files == nil {
		return nil, errNoProjectFiles
	}
	return a.files.LUT(path)
}

// LightmapSidecar loads a baked *.lightmaps.yaml sidecar at path through ModelResolver or Resolver when it is a scenemodel.LightmapSidecarResolver, and from the project's files otherwise.
func (a scene3DAssets) LightmapSidecar(path string) (*render3d.LightmapSidecarDoc, error) {
	if r, ok := a.models.(scenemodel.LightmapSidecarResolver); ok {
		return r.LightmapSidecar(path)
	}
	if r, ok := a.resolver.(scenemodel.LightmapSidecarResolver); ok {
		return r.LightmapSidecar(path)
	}
	if a.files == nil {
		return nil, errNoProjectFiles
	}
	return a.files.LightmapSidecar(path)
}

// Shader loads custom .wgsl or .kage shader source bytes at path through ModelResolver or Resolver when it is a scenemodel.ShaderResolver, and from the project's files otherwise.
func (a scene3DAssets) Shader(path string) ([]byte, error) {
	if r, ok := a.models.(scenemodel.ShaderResolver); ok {
		return r.Shader(path)
	}
	if r, ok := a.resolver.(scenemodel.ShaderResolver); ok {
		return r.Shader(path)
	}
	if a.files == nil {
		return nil, errNoProjectFiles
	}
	return a.files.Shader(path)
}

// Bytes reads raw binary asset bytes (such as UV2 .bin buffers or CSG/Label3D fonts) at path through ModelResolver or Resolver when it is a scenemodel.BytesResolver, and from the project's files otherwise.
func (a scene3DAssets) Bytes(path string) ([]byte, error) {
	if r, ok := a.models.(scenemodel.BytesResolver); ok {
		return r.Bytes(path)
	}
	if r, ok := a.resolver.(scenemodel.BytesResolver); ok {
		return r.Bytes(path)
	}
	if a.files == nil {
		return nil, errNoProjectFiles
	}
	return a.files.Bytes(path)
}

// Scene3D returns the open scene built in 3D by scenemodel.Build, the geometry and materials the 3D viewport draws and picks by, with its nodes posed as the viewport shows them: by the open animation clip at the playhead, by the running game while playing, and with the objects hidden in the editor (SetObjectHidden) and screen-space layers invisible. It returns nil and the error when the scene does not build, such as when a model it names does not load.
//
// Models, material files and images load through the editor's Resolver when it implements scenemodel.ModelResolver, sceneformat.MaterialResolver or scenemodel.ImageResolver, and from the open project's files otherwise. A scene that instances or inherits other scene files is resolved first (sceneformat.Resolve), with the Resolver as its sceneformat.SceneResolver. The scene is built again only when what it looks like changes, not when an object moves, so the result stays the same between such edits and its nodes move in place.
func (e *Editor) Scene3D() (*scenemodel.Built, error) {
	if e == nil {
		return nil, errors.New("editor: nil editor")
	}
	s := e.scene3D()
	return s.built, s.err
}

// scene3DFilesRoot returns the directory against which 3D scene assets are resolved: the project root
// when a project is open, or the open scene file's directory for a standalone saved scene.
func (e *Editor) scene3DFilesRoot() string {
	if e == nil {
		return ""
	}
	if e.ProjectPath != "" {
		return filepath.Dir(e.ProjectPath)
	}
	if e.FilePath != "" {
		return filepath.Dir(e.FilePath)
	}
	return ""
}

// scene3D brings the 3D build up to date with the open scene (or active history preview scene), building it again when its look changed, and returns it with its nodes posed (sync3D).
func (e *Editor) scene3D() *scene3DState {
	s := &e.s3d
	activeDoc := e.Doc
	if e.historyPanel.preview != nil && e.historyPanel.preview.doc != nil {
		activeDoc = e.historyPanel.preview.doc
	}
	if activeDoc == nil {
		// gen only grows, so a renderer still holding the last build's upload never takes the next build for it.
		*s = scene3DState{gen: s.gen, files: s.files, projectPath: s.projectPath, filesRoot: s.filesRoot, assetsRev: s.assetsRev, scenesRev: s.scenesRev, importRev: s.importRev, materialRev: s.materialRev, materialLibRev: s.materialLibRev, modelResolver: s.modelResolver}
		return s
	}
	filesRoot := e.scene3DFilesRoot()
	if e.ProjectPath != s.projectPath || filesRoot != s.filesRoot || e.assetsRev != s.assetsRev {
		// Files the editor moved, installed or rescanned may be what the cached models and materials came from, including the materials a project.Resolver serves.
		e.syncProjectAssets()
		s.files = nil
		s.stale = true
	}
	if e.scenesRev != s.scenesRev || e.subLevelsRev() != s.subLevelsRev {
		s.stale = true
	}
	if e.importRev != s.importRev || e.ModelResolver != s.modelResolver {
		s.files = nil
		s.stale = true
	}
	if s.files == nil && filesRoot != "" {
		s.files = scenemodel.NewAssets(newConfinedProjectDirFS(filesRoot))
	}
	libRev := e.currentMaterialLibRev()
	materialChanged := e.materialRev != s.materialRev || libRev != s.materialLibRev
	if materialChanged {
		s.stale = true
	}
	if s.stale || s.doc != activeDoc || e.playing {
		key, comparable := lookKey3D(activeDoc)
		slRev := e.subLevelsRev()
		if !comparable || s.world == nil || s.err != nil || key != s.key || e.ProjectPath != s.projectPath || filesRoot != s.filesRoot || e.assetsRev != s.assetsRev || (e.scenesRev != s.scenesRev && activeDoc.RefersToScenes()) || slRev != s.subLevelsRev || e.importRev != s.importRev || materialChanged || e.ModelResolver != s.modelResolver {
			e.build3D(s)
		}
		s.doc, s.key, s.stale = activeDoc, key, false
		s.projectPath, s.filesRoot, s.assetsRev, s.scenesRev, s.subLevelsRev, s.importRev, s.materialRev, s.materialLibRev, s.modelResolver = e.ProjectPath, filesRoot, e.assetsRev, e.scenesRev, slRev, e.importRev, e.materialRev, e.currentMaterialLibRev(), e.ModelResolver
	}
	if s.built != nil {
		e.sync3D(s)
	}
	return s
}

// viewportDataLayers3D returns doc with every data layer active and none editor-only, as BuildOptions.IgnoreDataLayers builds them, except the data layers named in unloaded, which stay unloaded with the data layers under them. Building that without IgnoreDataLayers shows every object but those of the unloaded sub-levels, whose objects still resolve so connections into them stay valid.
func viewportDataLayers3D(doc *sceneformat.SceneDoc, unloaded map[string]bool) *sceneformat.SceneDoc {
	out := *doc
	out.DataLayers = slices.Clone(doc.DataLayers)
	for i := range out.DataLayers {
		dl := &out.DataLayers[i]
		dl.EditorOnly = false
		if unloaded[dl.Name] {
			dl.State = sceneformat.DataLayerUnloaded
		} else {
			dl.State = sceneformat.DataLayerActive
		}
	}
	return &out
}

// build3D builds the open scene into a new world.
func (e *Editor) build3D(s *scene3DState) {
	s.gen++
	s.world, s.built, s.err, s.bounds, s.edges = nil, nil, nil, nil, nil
	doc := e.Doc
	if e.historyPanel.preview != nil && e.historyPanel.preview.doc != nil {
		doc = e.historyPanel.preview.doc
	}
	doc = e.docForEditorBuild(doc)
	if doc.RefersToScenes() {
		var scenes sceneformat.SceneResolver
		if lr := e.liveResolver(); lr != nil {
			scenes, _ = lr.(sceneformat.SceneResolver)
		}
		if scenes == nil {
			scenes, _ = e.Resolver.(sceneformat.SceneResolver)
		}
		resolved, err := sceneformat.Resolve(doc, scenes)
		if err != nil {
			s.err = err
			return
		}
		doc = resolved
	}
	world := scene3d.NewScene()
	// The viewport shows every object for editing, including those of unloaded, loaded and editor-only data layers, which a game's Build leaves out or disables.
	opts := scenemodel.BuildOptions{IgnoreDataLayers: true}
	if unloaded := e.unloadedSubLevels(); len(unloaded) > 0 {
		// Except the sub-levels the author unloaded in World Layers, which IgnoreDataLayers would build too.
		doc = viewportDataLayers3D(doc, unloaded)
		opts.IgnoreDataLayers = false
	}
	built, err := scenemodel.BuildWith(doc, world.Root(), scene3DAssets{models: e.ModelResolver, resolver: e.Resolver, files: s.files}, opts)
	if err != nil {
		s.err = err
		return
	}
	s.world, s.built = world, built
	s.bounds = make(map[string]math3d.AABB)
	built.AttachMeshColliders()
	for _, d := range built.Drawables {
		obj := built.Objects[d.Object]
		if obj == nil {
			continue
		}
		// The drawable's geometry in the space of its object's node: a model's child node is placed by the transforms of the nodes between them.
		rel := math3d.Mat4Identity()
		for n := d.Node; n != nil && n != obj; n = n.Parent() {
			rel = n.Local.ToMat4().Mul(rel)
		}
		b, ok := s.bounds[d.Object]
		if !ok {
			b = math3d.AABBEmpty()
		}
		s.bounds[d.Object] = b.Union(d.Node.LocalBounds.Transform(rel))
	}
	for _, t := range built.TerrainList {
		if t == nil || t.Node == nil || t.Heightmap == nil {
			continue
		}
		if e.terrainStateMatchesSceneTerrain(e.terrain, t) {
			// Keep unsaved in-memory sculpt/paint edits bound to the newly built terrain.
			t.Heightmap = e.terrain.hm
			t.LOD = t.Doc.BuildLOD(t.Heightmap)
			if s0, s1 := e.TerrainSplatMaps(); s0 != nil || s1 != nil {
				var s0Img, s1Img image.Image
				if s0 != nil {
					s0Img = s0
				}
				if s1 != nil {
					s1Img = s1
				}
				t.SetSplatMaps(s0Img, s1Img)
			}
			if e.terrain != nil && e.terrain.doc != nil {
				for _, bf := range t.Foliage {
					if bf == nil {
						continue
					}
					for i := range e.terrain.doc.Foliage {
						if e.terrain.doc.Foliage[i].Name == bf.Name {
							bf.Doc.Instances = slices.Clone(e.terrain.doc.Foliage[i].Instances)
							break
						}
					}
				}
			}
			_ = t.RebuildFoliage()
		}
		if tb := t.Heightmap.Bounds(); !tb.Empty() {
			s.bounds[t.Object] = tb
			t.Node.SetLocalBounds(tb)
		}
		t.Node.SetCollider(&terrainCollider{hm: t.Heightmap})
	}
}

// terrainCollider adapts a *world3d.Heightmap to scene3d.Collider so 3D viewport
// picking hits the live sculpted terrain surface without duplicating a triangle soup.
type terrainCollider struct {
	hm *world3d.Heightmap
}

func (c *terrainCollider) LocalBounds() math3d.AABB {
	if c == nil || c.hm == nil {
		return math3d.AABBEmpty()
	}
	return c.hm.Bounds()
}

func (c *terrainCollider) IntersectRay(worldRay math3d.Ray, worldMat math3d.Mat4) (float32, math3d.Vec3, int, bool) {
	if c == nil || c.hm == nil {
		return 0, math3d.Vec3{}, -1, false
	}
	localRay := worldRay
	var inv math3d.Mat4
	hasTransform := worldMat != math3d.Mat4Identity()
	if hasTransform {
		var ok bool
		inv, ok = worldMat.Inverse()
		if !ok {
			return 0, math3d.Vec3{}, -1, false
		}
		orig := inv.TransformPoint(worldRay.Origin)
		dir := inv.TransformDir(worldRay.Dir)
		dirLen := dir.Len()
		if dirLen <= 1e-12 {
			return 0, math3d.Vec3{}, -1, false
		}
		localRay = math3d.Ray{Origin: orig, Dir: dir.Scale(1 / dirLen)}
	}
	hit, ok := c.hm.Raycast(localRay, 50000)
	if !ok {
		return 0, math3d.Vec3{}, -1, false
	}
	worldPt := hit.Point
	worldN := hit.Normal
	if hasTransform {
		worldPt = worldMat.TransformPoint(hit.Point)
		nm := inv.Transpose()
		worldN = nm.TransformDir(hit.Normal)
		if worldN.LenSq() > 1e-12 {
			worldN = worldN.Norm()
		}
	}
	dirLenSq := worldRay.Dir.LenSq()
	if dirLenSq <= 1e-12 {
		return 0, math3d.Vec3{}, -1, false
	}
	t := worldPt.Sub(worldRay.Origin).Dot(worldRay.Dir) / dirLenSq
	if t < 0 {
		return 0, math3d.Vec3{}, -1, false
	}
	return t, worldN, -1, true
}

// sync3D poses the built nodes as the viewport shows the scene: each object's transform as the open clip or the running game poses it, the objects hidden in the editor invisible with their descendants, and each layer visible when it is visible and in world space. It touches a node only when that changes something.
func (e *Editor) sync3D(s *scene3DState) {
	e.syncBuilt3D(s.built)
}

func (e *Editor) syncBuilt3D(built *scenemodel.Built) {
	doc := e.resolvedDoc()
	if built == nil || doc == nil {
		return
	}
	for li := range doc.Layers {
		l := &doc.Layers[li]
		if ln := built.Layers[l.Name]; ln != nil {
			ln.Visible = l.IsVisible() && l.EffectiveSpace() != sceneformat.SpaceScreen
		}
		sceneformat.WalkObjects(l.Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			n := built.Objects[o.ID]
			if n == nil {
				return true
			}
			if t := sceneformat.ObjectLocalTransform3D(e.posed3D(o)); n.Local != t {
				n.SetLocal(t)
			}
			n.Visible = !e.hidden[o.ID] && !e.objectSubLevelHidden(o.ID)
			return true
		})
	}
	// Sync live light and 3D camera parameters in-place so handle drags (range, cone, FOV, far)
	// and inspector edits update without rebuilding meshes or GPU uploads.
	for _, l := range built.Lights {
		// A light imported from the object's model keeps the glTF light's values; only the object's own light follows its light field.
		if l == nil || l.ModelNode != "" {
			continue
		}
		if o, _ := e.FindResolvedObject(l.Object); o != nil {
			posed := e.posed3D(o)
			if posed.Light != nil {
				l.Doc = *posed.Light.Clone()
			}
		}
	}
	for _, c := range built.Cameras {
		if c == nil {
			continue
		}
		if o, _ := e.FindResolvedObject(c.Object); o != nil {
			posed := e.posed3D(o)
			if posed.Camera != nil {
				c.Doc = *posed.Camera.Clone()
			}
		}
	}
	for _, rp := range built.ReflectionProbes {
		if rp == nil {
			continue
		}
		if o, _ := e.FindResolvedObject(rp.Object); o != nil {
			posed := e.posed3D(o)
			if posed.ReflectionProbe != nil {
				rp.Doc = *posed.ReflectionProbe.Clone()
			}
		}
	}
	for _, g := range built.LightProbeGrids {
		if g == nil {
			continue
		}
		if o, _ := e.FindResolvedObject(g.Object); o != nil {
			posed := e.posed3D(o)
			if posed.LightProbeGrid != nil {
				g.Doc = *posed.LightProbeGrid.Clone()
			}
		}
	}
}

// geometryBounds3D returns the bounds of the geometry object id draws itself, in its node's space before its transform, when the 3D build gives it any. It reads the build as it stands: the caller brings it up to date (scene3D).
func (e *Editor) geometryBounds3D(id string) (math3d.AABB, bool) {
	b, ok := e.s3d.bounds[id]
	return b, ok && !b.Empty()
}

// pickGeometry3D returns the resolved scene object whose geometry the ray from orig along dir hits first, passing over geometry that belongs to an object hidden or locked in the editor or under one.
func (e *Editor) pickGeometry3D(s *scene3DState, orig, dir [3]float64) (id string, ok bool) {
	_, id, ok = e.rayGeometry3D(s, orig, dir)
	return id, ok
}

// docObjectFor returns id when the resolved scene holds an object with it (local, instanced, or inherited), falling back to the nearest ancestor held in the scene, or "" for none.
func (e *Editor) docObjectFor(id string) string {
	for id != "" {
		if obj, _ := e.FindResolvedObject(id); obj != nil {
			return id
		}
		i := strings.LastIndexByte(id, '/')
		if i < 0 {
			return ""
		}
		id = id[:i]
	}
	return ""
}

// pickBlocked3D reports whether the object id, or one of its ancestors, is hidden or locked in the editor, or its layer is locked, so a press passes through it.
func (e *Editor) pickBlocked3D(id string) bool {
	if _, layerName := e.FindResolvedObject(id); layerName != "" && e.layerLocked[layerName] {
		return true
	}
	for _, o := range e.resolvedObjectPath(id) {
		if e.hidden[o.ID] || e.locked[o.ID] || e.objectSubLevelFrozen(o.ID) {
			return true
		}
	}
	return false
}

// meshEdges3D returns the distinct edges of the triangles of m, as pairs of indices into its positions, made once per mesh of the build.
func (s *scene3DState) meshEdges3D(id uint32, m render3d.Mesh) [][2]uint32 {
	if edges, ok := s.edges[id]; ok {
		return edges
	}
	index := func(i int) uint32 {
		if len(m.Indices) == 0 {
			return uint32(i)
		}
		return m.Indices[i]
	}
	count := len(m.Indices)
	if count == 0 {
		count = len(m.Positions)
	}
	seen := make(map[[2]math3d.Vec3]bool)
	var edges [][2]uint32
	for t := 0; t+2 < count; t += 3 {
		tri := [3]uint32{index(t), index(t + 1), index(t + 2)}
		for k := range 3 {
			a, b := tri[k], tri[(k+1)%3]
			// Two vertices at the same place, as a flat-shaded or UV-seamed mesh splits them, make one edge.
			pa, pb := m.Positions[a], m.Positions[b]
			if pa == pb {
				continue
			}
			if lessVec3(pb, pa) {
				pa, pb = pb, pa
			}
			key := [2]math3d.Vec3{pa, pb}
			if seen[key] {
				continue
			}
			seen[key] = true
			edges = append(edges, [2]uint32{a, b})
		}
	}
	if s.edges == nil {
		s.edges = make(map[uint32][][2]uint32)
	}
	s.edges[id] = edges
	return edges
}

// lessVec3 orders positions by X, then Y, then Z, so an edge's two ends make one key whichever way a triangle walks it.
func lessVec3(a, b math3d.Vec3) bool {
	if a.X != b.X {
		return a.X < b.X
	}
	if a.Y != b.Y {
		return a.Y < b.Y
	}
	return a.Z < b.Z
}

// lookKey3D returns a hash of everything in doc that decides what its 3D build draws, leaving out the transforms that sync3D applies in place: the scene it inherits and its overrides, its layers, and each object's place in the tree, look (mesh, model, modelNode, modelMesh, material), instanced scene and overrides. comparable is false when an override holds a value JSON cannot encode, so the key cannot tell whether it changed.
func lookKey3D(doc *sceneformat.SceneDoc) (key uint64, comparable bool) {
	h := fnv.New64a()
	comparable = true
	writeJSON := func(v any) {
		data, err := json.Marshal(v)
		if err != nil {
			comparable = false
			return
		}
		h.Write(data)
	}
	str := func(s string) {
		var n [8]byte
		binary.LittleEndian.PutUint64(n[:], uint64(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	str(doc.Inherits)
	str(doc.Lightmaps)
	str(doc.Modulate)
	// JSON orders map keys and follows pointers, so equal overrides and environments hash equally.
	writeJSON(doc.Environment)
	writeJSON(doc.Overrides)
	writeJSON(doc.LayerOverrides)
	for li := range doc.Layers {
		l := &doc.Layers[li]
		str("layer")
		str(l.Name)
		var walk func(objs []sceneformat.ObjectDoc)
		walk = func(objs []sceneformat.ObjectDoc) {
			str("[")
			for oi := range objs {
				o := &objs[oi]
				str(o.ID)
				str(o.Mesh)
				writeJSON(o.Subdivide)
				str(o.Model)
				str(o.ModelNode)
				str(o.ModelMesh)
				writeJSON(o.Array)
				writeJSON(o.MorphWeights)
				writeJSON(o.NodeMasks)
				writeJSON(o.ModelLights)
				writeJSON(o.ModelLightIntensity)
				str(o.GridMap)
				str(o.Terrain)
				str(o.Material)
				writeJSON(o.LocalMaterial)
				writeJSON(o.MaterialOverlay)
				writeJSON(o.ShaderParams)
				writeJSON(o.Occluder)
				str(string(o.CastShadow))
				writeJSON(o.RayVisibility)
				writeJSON(o.Holdout)
				writeJSON(o.ShadowCatcher)
				writeJSON(o.Layers)
				writeJSON(o.VisibilityRange)
				writeJSON(o.SkipOcclusion)
				writeJSON(o.Deform)
				writeJSON(o.ExtraCullMargin)
				writeJSON(o.FlipX)
				writeJSON(o.FlipY)
				writeJSON(o.Alpha)
				str(o.Modulate)
				str(o.SelfModulate)
				writeJSON(o.Visible)
				str(o.Tint)
				writeJSON(o.CSG)
				writeJSON(o.Skin)
				writeJSON(o.FogVolume)
				writeJSON(o.SmokeDomain)
				writeJSON(o.Decal)
				writeJSON(o.Fur)
				writeJSON(o.Particles3D)
				writeJSON(o.Label3D)
				writeJSON(o.Sprite3D)
				writeJSON(o.Path3D)
				writeJSON(o.Lightmap)
				str(o.Scene)
				// Light presence, kind, shadow settings, projector, masks and bake mode decide GPU allocations in scenemodel.Renderer;
				// intensity, color, range and cone angles sync in place via sync3D.
				if o.Light != nil {
					str("light:" + string(o.Light.Kind))
					if o.Light.Shadows {
						str("shadows")
					}
					str(o.Light.Projector)
					str(string(o.Light.Bake))
					writeJSON(o.Light.LightMask)
					writeJSON(o.Light.ShadowMask)
					writeJSON(o.Light.Shadow)
				}
				if o.Camera != nil {
					str("camera3d")
				}
				if o.ReflectionProbe != nil {
					str("reflprobe")
					str(o.ReflectionProbe.Cubemap)
					writeJSON(o.ReflectionProbe.Resolution)
				}
				if o.LightProbeGrid != nil {
					str("lightprobegrid")
					str(o.LightProbeGrid.Data)
				}
				if cloth, ok := o.Components[sceneformat.Cloth3DComponentName]; ok {
					writeJSON(cloth)
				}
				writeJSON(o.Overrides)
				walk(o.Children)
			}
			str("]")
		}
		walk(l.Objects)
	}
	return h.Sum64(), comparable
}
