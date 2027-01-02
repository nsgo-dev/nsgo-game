package lightbake

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// cameraGeometry is what RenderCamera makes of the meshes of a scene before it traces them, which its lights and its sky have no part in and the camera only where it decides how finely a mesh is diced.
type cameraGeometry struct {
	// scene holds the meshes as they are traced.
	scene        *Scene
	displacement DisplacementStats
	materials    []Material
	tris         []bvhTriangle
	bvh          *BVH
	textures     map[cameraTexKey]*rgbaTexture
	// subsurface reports whether light may walk at random under some surface, and meshBounds is then the box of every mesh whose surface it may.
	subsurface        bool
	meshBounds        []math3d.AABB
	bevelGroups       []int
	emissives         []emissiveTri
	totalEmissiveFlux float32
	hasTransmissive   bool
	// unready does what only tracing on the host needs, nil once it is done.
	unready func()
	// made is what the geometry was made from.
	made geometrySource
}

// geometrySource is everything a cameraGeometry depends on.
type geometrySource struct {
	meshes        []StaticMesh
	furs          []strandCurves
	ignoreCulling bool
	cullCamera    bool
	// noOcclusionMaps is CameraRenderOptions.IgnoreOcclusionMaps.
	noOcclusionMaps bool
	hair            *HairOptions
	dicing          *dicedView
}

// dicedView is where displaced meshes were diced for.
type dicedView struct {
	options       DisplacementOptions
	camera        scene3d.Camera
	panorama      CameraPanorama
	width, height int
}

// readyHost does what g still lacks for tracing on the host.
func (g *cameraGeometry) readyHost() {
	if g.unready != nil {
		g.unready()
		g.unready = nil
	}
}

// sceneWith returns g's meshes in scene, which g was made from or for.
func (g *cameraGeometry) sceneWith(scene *Scene) *Scene {
	out := *scene
	out.Meshes, out.motion = g.scene.Meshes, g.scene.motion
	return &out
}

// newCameraGeometry prepares the meshes of scene for opts, and the displaced ones among them for cam. decoded holds textures of an earlier geometry, which it takes the pixels of its own from.
func newCameraGeometry(scene *Scene, cam *scene3d.Camera, pano *panoramaCamera, opts *CameraRenderOptions, decoded map[cameraTexKey]*rgbaTexture) (*cameraGeometry, error) {
	scene = scene.solidGlass()
	if opts.IgnoreCulling {
		scene = scene.ignoringCulling(true)
	}
	if opts.IgnoreOcclusionMaps {
		scene = scene.withoutOcclusionMaps()
	}
	motion := scene.motion
	scene, displacement, err := displaceScene(scene, cam, pano, opts.Width, opts.Height, opts.Displacement)
	if err != nil {
		return nil, err
	}
	if displacement.Meshes > 0 && motion != nil {
		// scene is a copy by now, so it can take a motion of its own.
		if scene.motion, err = motion.displaced(scene.Meshes); err != nil {
			return nil, err
		}
	}

	materials := make([]Material, len(scene.Meshes))
	sm := newSurfaceMaps(len(scene.Meshes))
	g := &cameraGeometry{displacement: displacement, materials: materials, scene: scene}
	g.subsurface = slices.ContainsFunc(scene.Meshes, func(m StaticMesh) bool { return materialHasRandomWalkSubsurface(&m.Material) })
	var meshBounds []math3d.AABB
	if g.subsurface {
		meshBounds = make([]math3d.AABB, len(scene.Meshes))
		for i := range meshBounds {
			meshBounds[i] = math3d.AABBEmpty()
		}
	}
	var tris []bvhTriangle
	for i := range scene.Meshes {
		mesh := &scene.Meshes[i]
		if err := mesh.Mesh.Validate(); err != nil {
			return nil, fmt.Errorf("lightbake: object %q part %d invalid mesh: %w", mesh.Object, mesh.Part, err)
		}
		materials[i] = mesh.Material
		if err := materials[i].normalizeSurfaceProbes(); err != nil {
			return nil, fmt.Errorf("lightbake: object %q part %d: %w", mesh.Object, mesh.Part, err)
		}
		if err := materials[i].normalizeSpecular(); err != nil {
			return nil, fmt.Errorf("lightbake: object %q part %d: %w", mesh.Object, mesh.Part, err)
		}
		if err := materials[i].normalizeIridescence(); err != nil {
			return nil, fmt.Errorf("lightbake: object %q part %d: %w", mesh.Object, mesh.Part, err)
		}
		if err := materials[i].normalizeDispersion(); err != nil {
			return nil, fmt.Errorf("lightbake: object %q part %d: %w", mesh.Object, mesh.Part, err)
		}
		world := mesh.World
		if world == (math3d.Mat4{}) {
			world = math3d.Mat4Identity()
		}
		ma := sm.addMesh(i, mesh, world)
		mirrored := (world.Mat3().Det() < 0) != mesh.skinMirrored
		isRandomWalkMesh := materialHasRandomWalkSubsurface(&mesh.Material)
		emit := func(_ int, idx [3]uint32, tri bvhTriangle) {
			tri.matIdx = i
			// A transmissive mesh bounds a solid, so rays inside it must hit its back faces to leave.
			// Random-walk subsurface walks query back faces directly via BVH.intersectMat without altering external single-sided culling, shadows, or emissive MIS.
			tri.doubleSided = mesh.Material.DoubleSided || (mesh.Material.Transmission > 0 && !mesh.Material.Unlit)
			tri.unculled = mesh.Material.unculled
			tri.cullCamera = tri.unculled && opts.CullCamera
			tri.alphaTested = ma.alphaTested()
			tri.effect = mesh.Material.isEffect()
			tri.noShadow = !mesh.Material.shadow.CastsShadow()
			tri.shadowOnly = !mesh.Material.shadow.DrawsMain()
			tri.setRays(mesh.rays)
			tri.origIdx = len(tris)
			sm.addTri(&ma, len(tris), idx)
			if isRandomWalkMesh {
				meshBounds[i] = meshBounds[i].Union(tri.bounds)
			}
			tris = append(tris, tri)
		}
		if moving := scene.motion.mesh(i); moving != nil {
			moving.build(len(tris), mesh.Mesh, mirrored, emit)
		} else {
			forEachWorldTriangle(mesh.Mesh, world, mirrored, emit)
		}
	}
	g.tris, g.meshBounds = tris, meshBounds
	g.emissives, g.totalEmissiveFlux = buildEmissiveTable(tris, materials, true)
	g.hasTransmissive = slices.ContainsFunc(materials, func(m Material) bool { return m.Transmission > 0 && !m.Unlit })
	g.bevelGroups = bevelGroups(scene.Meshes)
	g.bvh = newBVH(scene.motion.stillTriangles(tris))
	if decoded != nil {
		sm.reuse(decoded)
	}
	if scene.motion == nil {
		// Moving corners would not stay convex.
		sm.td.sheets = blendedSheets(tris, materials)
	}
	sm.attachUndecoded(g.bvh)
	g.textures = sm.cache
	g.unready = func() {
		g.bvh.build()
		sm.decode()
	}
	if opts.Hair != nil && len(scene.furs) > 0 {
		model, err := opts.Hair.model()
		if err != nil {
			return nil, err
		}
		if g.bvh.curves = buildCurves(scene.furs, model); g.bvh.curves != nil {
			g.bvh.shadowFlagged = g.bvh.shadowFlagged || g.bvh.curves.shadowFlagged()
		}
	}
	return g, nil
}

// withoutOcclusionMaps returns scene with materials that have no occlusion texture.
func (scene *Scene) withoutOcclusionMaps() *Scene {
	out := *scene
	out.Meshes = slices.Clone(scene.Meshes)
	for i := range out.Meshes {
		out.Meshes[i].Material.OcclusionTexture = nil
	}
	return &out
}

// reuse takes the pixels of the textures that decoded already has.
func (s *surfaceMaps) reuse(decoded map[cameraTexKey]*rgbaTexture) {
	for k, t := range s.cache {
		if d := decoded[k]; t != nil && d != nil {
			// The maps hold t itself.
			*t = *d
		}
	}
}

// keptCamera is what the renders of a CameraScene leave for the next.
type keptCamera struct {
	geometry *cameraGeometry
	skies    skyDistributions
	// device has the geometry on a ray-query device.
	device rqKept
}

func (k *keptCamera) onDevice() *rqKept {
	if k == nil {
		return nil
	}
	return &k.device
}

// geometryOf returns the geometry of scene for a render through cam with opts: the one k has, if nothing it was made from is another now, or a new one.
func (k *keptCamera) geometryOf(scene *Scene, cam *scene3d.Camera, pano *panoramaCamera, opts *CameraRenderOptions) (*cameraGeometry, error) {
	if k == nil {
		return newCameraGeometry(scene, cam, pano, opts, nil)
	}
	from := geometrySource{meshes: scene.Meshes, furs: scene.furs, ignoreCulling: opts.IgnoreCulling, cullCamera: opts.CullCamera, noOcclusionMaps: opts.IgnoreOcclusionMaps, hair: opts.Hair}
	if slices.ContainsFunc(scene.Meshes, func(m StaticMesh) bool { return m.Material.displaces() }) {
		dicing, err := opts.Displacement.normalized()
		if err != nil {
			return nil, err
		}
		from.dicing = &dicedView{options: dicing}
		if !(dicing.EdgeLength > 0) {
			from.dicing.camera, from.dicing.panorama, from.dicing.width, from.dicing.height = *cam, opts.Panorama, opts.Width, opts.Height
		}
	}
	var decoded map[cameraTexKey]*rgbaTexture
	if g := k.geometry; g != nil {
		if g.made.same(&from) {
			g.made.meshes = scene.Meshes
			g.turnTo(cam)
			return g, nil
		}
		decoded = g.textures
	}
	// Two geometries of a large scene need not be in memory at once.
	k.geometry = nil
	k.device.closeScenes()
	g, err := newCameraGeometry(scene, cam, pano, opts, decoded)
	if err != nil {
		return nil, err
	}
	g.made = from
	k.geometry = g
	return g, nil
}

// turnTo makes cam the camera whose distance the terrains shade by.
func (g *cameraGeometry) turnTo(cam *scene3d.Camera) {
	for i := range g.scene.Meshes {
		if t := g.scene.Meshes[i].terrain; t != nil {
			t.camPos, t.camEye = cam.Pos, cam.Eye()
		}
	}
}

func (a *geometrySource) same(b *geometrySource) bool {
	return a.ignoreCulling == b.ignoreCulling && a.cullCamera == b.cullCamera && a.noOcclusionMaps == b.noOcclusionMaps && reflect.DeepEqual(a.hair, b.hair) && samePointee(a.dicing, b.dicing) &&
		slices.EqualFunc(a.furs, b.furs, sameFur) && slices.EqualFunc(a.meshes, b.meshes, sameMesh)
}

func samePointee[T comparable](a, b *T) bool {
	return a == b || (a != nil && b != nil && *a == *b)
}

// sameMesh reports whether a and b are traced and shaded alike.
func sameMesh(a, b StaticMesh) bool {
	if a.Object != b.Object || a.Part != b.Part || a.World != b.World || a.Layer != b.Layer || a.LightMask != b.LightMask || a.ShadowMask != b.ShadowMask ||
		a.skinMirrored != b.skinMirrored || a.instance != b.instance || a.rays != b.rays || a.material != b.material || a.source != b.source {
		return false
	}
	return sameMaterial(a.Material, b.Material) && sameTerrain(a.terrain, b.terrain) && slices.EqualFunc(a.decals, b.decals, sameDecal) && sameVertices(&a.Mesh, &b.Mesh)
}

func sameVertices(a, b *render3d.Mesh) bool {
	return sameSlice(a.Positions, b.Positions) && sameSlice(a.Normals, b.Normals) && sameSlice(a.UVs, b.UVs) && sameSlice(a.Indices, b.Indices) &&
		sameSlice(a.LinearColors, b.LinearColors) && sameSlice(a.Tangents, b.Tangents) && sameSlice(a.UV2s, b.UV2s) && sameSlice(a.Colors, b.Colors) &&
		reflect.DeepEqual(a.ExtraUVs, b.ExtraUVs) && reflect.DeepEqual(a.ExtraColors, b.ExtraColors) && reflect.DeepEqual(a.Custom, b.Custom)
}

// sameMaterial compares what a and b point to where partMaterial makes it anew each time. Textures are the same when their images are.
func sameMaterial(a, b Material) bool {
	if !samePointee(a.LobeUVs, b.LobeUVs) {
		return false
	}
	sa, sb := a.Samplers.all(), b.Samplers.all()
	for i := range sa {
		if !samePointee(sa[i], sb[i]) {
			return false
		}
	}
	a.LobeUVs, a.Samplers = b.LobeUVs, b.Samplers
	return a == b
}

func (s *TextureSamplers) all() [16]*render3d.SamplerOptions {
	return [...]*render3d.SamplerOptions{
		s.BaseColor, s.MetallicRoughness, s.Normal, s.Emissive, s.Occlusion, s.Transmission,
		s.SheenColor, s.SheenRoughness, s.Subsurface, s.SubsurfaceColor, s.Thickness,
		s.Specular, s.SpecularColor, s.Iridescence, s.IridescenceThickness, s.Displacement,
	}
}

func sameTerrain(a, b *terrainShading) bool {
	return a == b || (a != nil && b != nil && reflect.DeepEqual(a.mat, b.mat))
}

func sameDecal(a, b *cameraDecal) bool {
	if a == b {
		return true
	}
	x, y := *a, *b
	if !sameDecalTexture(x.tex, y.tex) || !sameDecalTexture(x.normal, y.normal) {
		return false
	}
	x.tex, x.normal = y.tex, y.normal
	return x == y
}

// sameDecalTexture reports whether a and b read one image. Every decal reads its images alike.
func sameDecalTexture(a, b *cameraTex) bool {
	return a == b || (a != nil && b != nil && a.rgbaTexture == b.rgbaTexture)
}

// skyDistributions holds the distributions of the last skies that were sampled as lights. A nil one works each out anew.
type skyDistributions struct {
	kept []keptSky
}

type keptSky struct {
	// sky is without its pointers, whose values follow: the zero matrix and no dimmed stand for nil.
	sky      Sky
	rotation math3d.Mat4
	dimmed   bool
	lighting float32
	dist     *skyDistribution
}

// maxKeptSkies covers a picture taken before a few backdrops in turn.
const maxKeptSkies = 4

func (k *skyDistributions) of(s *Sky) *skyDistribution {
	if k == nil {
		return newSkyDistribution(s)
	}
	key := keptSky{sky: *s}
	if s.GradientRotation != nil {
		key.rotation = *s.GradientRotation
	}
	if s.Lighting != nil {
		key.dimmed, key.lighting = true, *s.Lighting
	}
	key.sky.GradientRotation, key.sky.Lighting = nil, nil
	for i, had := range k.kept {
		key.dist = had.dist
		if had == key {
			k.kept = append(slices.Delete(k.kept, i, i+1), had)
			return had.dist
		}
	}
	key.dist = newSkyDistribution(s)
	if len(k.kept) == maxKeptSkies {
		k.kept = slices.Delete(k.kept, 0, 1)
	}
	k.kept = append(k.kept, key)
	return key.dist
}

func (k *keptCamera) skyDistributions() *skyDistributions {
	if k == nil {
		return nil
	}
	return &k.skies
}
