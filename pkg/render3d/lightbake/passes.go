package lightbake

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// CameraPasses is a set of the passes RenderCamera can record beside the image; combine them with |. See [CameraPassImages] for what each holds.
type CameraPasses uint16

const (
	// PassDiffuse, PassGlossy and PassTransmission split the light that surfaces send to the camera by the lobe it left the first surface through.
	PassDiffuse CameraPasses = 1 << iota
	PassGlossy
	PassTransmission
	// PassEmission is the light of emissive and unlit surfaces the camera sees, and PassEnvironment that of the sky behind the scene.
	PassEmission
	PassEnvironment
	// The data passes describe the first surface the camera sees.
	PassDepth
	PassNormal
	PassPosition
	PassUV
	PassAlbedo
	PassObjectIndex
	PassMaterialIndex
	// PassDenoise records what a denoiser wants to know about each pixel; see [CameraDenoiseGuides]. Unlike the others it is also recorded where a ray-query device traces whole paths.
	PassDenoise

	// PassLight is every light pass, which together add up to the image, and PassData every data pass.
	PassLight = PassDiffuse | PassGlossy | PassTransmission | PassEmission | PassEnvironment
	PassData  = PassDepth | PassNormal | PassPosition | PassUV | PassAlbedo | PassObjectIndex | PassMaterialIndex
)

// CameraLightGroup names light sources whose light [RenderCamera] also records in a buffer of its own.
type CameraLightGroup struct {
	// Name identifies the group; it must be unique and not empty.
	Name string
	// Objects are the IDs of the scene objects whose lights, emissive materials and unlit materials belong to the group. An object belongs to one group at most.
	Objects []string
	// Environment puts the sky and the ambient light into the group; one group at most sets it.
	Environment bool
}

// CameraLightGroups lists light groups.
type CameraLightGroups []CameraLightGroup

// CameraLobePass is the light that reaches the camera through one kind of lobe of the first surface it sees. Direct arrived there from a light, an emitter or the environment, and Indirect after further bounces or as a photon caustic. Both are divided by Color, the lobe's own reflectance or transmittance, so (Direct + Indirect) * Color is the light itself.
//
// A channel whose light has no color to divide by, such as the edge reflections of a surface with an IOR of 1, holds the light itself with a Color of 1.
type CameraLobePass struct {
	Direct, Indirect, Color []math3d.Vec3
}

// CameraPassImages holds the passes [RenderCamera] recorded, each buffer in the order of [CameraImage].Pix and nil when it was not asked for.
//
// The light passes are averaged like Pix, so (Direct + Indirect) * Color of the three lobes plus Emission plus Environment is Pix up to rounding, whatever the clamps, and so is the sum of LightGroups and Ungrouped. A pixel that is transparent to a holdout or to the sky of an image with [CameraImage].Alpha has no light in any pass, as in Pix, and neither has a shadow catcher.
//
// The data passes describe the first surface each camera ray reaches: surfaces it passes through by their alpha are skipped, and so are the additive, multiply and screen blends, labels and sprites composited over what lies behind them, holdouts and shadow catchers. They are averaged over the samples that reach a surface, whose share of the pixel is Coverage.
type CameraPassImages struct {
	// Diffuse covers the diffuse, sheen and subsurface lobes, Glossy the specular and clearcoat reflections, and Transmission refractions.
	Diffuse, Glossy, Transmission CameraLobePass
	// Emission is the light of emissive and unlit surfaces in plain view, and Environment that of the sky, neither having been scattered. The light they cast on surfaces is in the lobe passes.
	Emission, Environment []math3d.Vec3
	// LightGroups holds the light of each of CameraRenderOptions.LightGroups, in their order, and Ungrouped that of every other source. They are nil without light groups.
	LightGroups [][]math3d.Vec3
	Ungrouped   []math3d.Vec3

	// Coverage is the share of each pixel's samples that reached a surface, recorded with any data pass.
	Coverage []float32
	// Depth is the distance from the camera along its forward axis, as a depth buffer orders it, in world units; it is +Inf where no sample reached a surface.
	Depth []float32
	// Normal is the world-space shading normal, normal map included, on the side the camera sees. An average over an edge is shorter than 1.
	Normal []math3d.Vec3
	// Position is the world-space hit position.
	Position []math3d.Vec3
	// UV is the mesh's first texture coordinate, before the material's UV transform.
	UV []math3d.Vec2
	// Albedo is the linear base color, textures, vertex colors and the object's color included.
	Albedo []math3d.Vec3
	// ObjectIndex and MaterialIndex are indices into Objects and Materials, or -1 where no sample reached a surface. Indices cannot be averaged, so a pixel takes the one most of its samples saw, the smaller of equals.
	ObjectIndex, MaterialIndex []int32
	// Objects lists the IDs of the scene's traced objects, and Materials its materials, each by the first object part that uses it, whether the camera sees them or not.
	Objects   []string
	Materials []CameraPassMaterial

	// Denoise holds the guides PassDenoise asks for, nil without it.
	Denoise *CameraDenoiseGuides
}

// CameraPassMaterial identifies a material by a part of an object that uses it.
type CameraPassMaterial struct {
	Object string
	Part   int
}

// lightGroups returns the light groups of o, nil for none.
func (o *CameraRenderOptions) lightGroups() CameraLightGroups {
	if o.LightGroups == nil {
		return nil
	}
	return *o.LightGroups
}

// lightPassesWanted reports whether o asks for anything that needs the light split by its path.
func (o *CameraRenderOptions) lightPassesWanted() bool {
	return o.Passes&(PassLight|PassDenoise) != 0 || len(o.lightGroups()) > 0
}

// validatePasses checks the pass selection and the light groups of o.
func (o *CameraRenderOptions) validatePasses() error {
	if extra := o.Passes &^ (PassLight | PassData | PassDenoise); extra != 0 {
		return fmt.Errorf("lightbake: unknown camera passes %#x", uint16(extra))
	}
	if o.Hardware != nil && o.HardwareShadows && o.HardwareShading && o.lightPassesWanted() {
		return errors.New("lightbake: camera light passes and light groups cannot be combined with HardwareShading, which returns the light of all lobes and lights summed; data passes can")
	}
	names, objects := map[string]bool{}, map[string]string{}
	environment := ""
	for i, g := range o.lightGroups() {
		if g.Name == "" {
			return fmt.Errorf("lightbake: camera light group %d has no name", i)
		}
		if names[g.Name] {
			return fmt.Errorf("lightbake: camera light group %q is defined twice", g.Name)
		}
		names[g.Name] = true
		if len(g.Objects) == 0 && !g.Environment {
			return fmt.Errorf("lightbake: camera light group %q is empty", g.Name)
		}
		if g.Environment {
			if environment != "" {
				return fmt.Errorf("lightbake: the environment is in camera light groups %q and %q", environment, g.Name)
			}
			environment = g.Name
		}
		for _, id := range g.Objects {
			if other, ok := objects[id]; ok {
				return fmt.Errorf("lightbake: object %q is listed twice, in camera light groups %q and %q", id, other, g.Name)
			}
			objects[id] = g.Name
		}
	}
	return nil
}

// checkLightGroups reports the first object of o's light groups that built does not have. An object that gives no light now, for example because it is hidden, is no error.
func (o *CameraRenderOptions) checkLightGroups(built *scenemodel.Built) error {
	for _, g := range o.lightGroups() {
		for _, id := range g.Objects {
			if built.Objects[id] == nil {
				return fmt.Errorf("lightbake: camera light group %q lists object %q, which the scene does not have", g.Name, id)
			}
		}
	}
	return nil
}

// passKind is the pass a contribution of light goes to while it has not scattered, the first three being the lobes that scatter it.
type passKind uint8

const (
	diffusePass passKind = iota
	glossyPass
	transmissionPass
	emissionPass
	environmentPass
	passKinds
	lobePasses = emissionPass
)

// passFilm is what the passes of one render share: the selection, the buffers, and the light group, object and material of everything in the scene.
type passFilm struct {
	sel          CameraPasses
	light, data  bool
	out          *CameraPassImages
	eye, forward math3d.Vec3
	// groups counts the light groups, and is also the group of ungrouped light.
	groups                        int
	lightGroup, meshGroup         []int32
	skyGroup                      int32
	objectOfMesh, materialsOfMesh []int32
}

// newPassFilm returns the film for the passes o asks for, or nil when it asks for none.
func newPassFilm(scene *Scene, cam *scene3d.Camera, o *CameraRenderOptions) *passFilm {
	if o.Passes == 0 && len(o.lightGroups()) == 0 {
		return nil
	}
	n := o.Width * o.Height
	f := &passFilm{sel: o.Passes, light: o.lightPassesWanted(), data: o.Passes&PassData != 0, eye: cam.Pos, forward: cam.Forward(), groups: len(o.lightGroups()), out: &CameraPassImages{}}
	vec := func(pass CameraPasses) []math3d.Vec3 {
		if o.Passes&pass == 0 {
			return nil
		}
		return make([]math3d.Vec3, n)
	}
	lobe := func(pass CameraPasses) CameraLobePass {
		return CameraLobePass{Direct: vec(pass), Indirect: vec(pass), Color: vec(pass)}
	}
	out := f.out
	out.Diffuse, out.Glossy, out.Transmission = lobe(PassDiffuse), lobe(PassGlossy), lobe(PassTransmission)
	out.Emission, out.Environment = vec(PassEmission), vec(PassEnvironment)
	out.Normal, out.Position, out.Albedo = vec(PassNormal), vec(PassPosition), vec(PassAlbedo)
	if f.sel&PassDenoise != 0 {
		out.Denoise = newDenoiseGuides(n)
	}
	if f.data {
		out.Coverage = make([]float32, n)
	}
	if f.sel&PassDepth != 0 {
		out.Depth = make([]float32, n)
	}
	if f.sel&PassUV != 0 {
		out.UV = make([]math3d.Vec2, n)
	}
	if f.sel&PassObjectIndex != 0 {
		out.ObjectIndex = make([]int32, n)
		index := map[string]int32{}
		for i := range scene.Meshes {
			id := scene.Meshes[i].Object
			k, ok := index[id]
			if !ok {
				k = int32(len(out.Objects))
				index[id], out.Objects = k, append(out.Objects, id)
			}
			f.objectOfMesh = append(f.objectOfMesh, k)
		}
	}
	if f.sel&PassMaterialIndex != 0 {
		out.MaterialIndex = make([]int32, n)
		index := map[int]int32{}
		for i := range scene.Meshes {
			m := &scene.Meshes[i]
			k, ok := index[m.material]
			if !ok || m.material == 0 {
				k = int32(len(out.Materials))
				index[m.material], out.Materials = k, append(out.Materials, CameraPassMaterial{Object: m.Object, Part: m.Part})
			}
			f.materialsOfMesh = append(f.materialsOfMesh, k)
		}
	}
	if !f.light {
		return f
	}
	group := map[string]int32{}
	f.skyGroup = int32(f.groups)
	for i, g := range o.lightGroups() {
		for _, id := range g.Objects {
			group[id] = int32(i)
		}
		if g.Environment {
			f.skyGroup = int32(i)
		}
		out.LightGroups = append(out.LightGroups, make([]math3d.Vec3, n))
	}
	if f.groups > 0 {
		out.Ungrouped = make([]math3d.Vec3, n)
	}
	of := func(object string) int32 {
		if g, ok := group[object]; ok {
			return g
		}
		return int32(f.groups)
	}
	for i := range scene.Lights {
		f.lightGroup = append(f.lightGroup, of(scene.Lights[i].object))
	}
	for i := range scene.Meshes {
		f.meshGroup = append(f.meshGroup, of(scene.Meshes[i].Object))
	}
	return f
}

// images returns the buffers f fills, nil for no passes.
func (f *passFilm) images() *CameraPassImages {
	if f == nil {
		return nil
	}
	return f.out
}

// recording returns rt, or with passes or path guiding a copy of it with a recorder and a guide of its own, for one goroutine that renders whole pixels.
func (rt *rayTracer) recording() *rayTracer {
	if rt.passes == nil && rt.guide == nil {
		return rt
	}
	c := *rt
	c.guide = rt.guide.forPaths()
	if rt.passes == nil {
		return &c
	}
	c.rec = &passPixel{film: rt.passes, light: rt.passes.light, groups: make([]rgbSum, rt.passes.groups+1)}
	if rt.passes.sel&PassDenoise != 0 {
		c.rec.denoise = &guidePixel{}
	}
	if rt.causticMap != nil {
		cm := *rt.causticMap
		cm.rec, c.causticMap = c.rec, &cm
	}
	return &c
}

// rgbSum accumulates linear light in double precision, so that the passes of a pixel add up to its color for any number of samples.
type rgbSum [3]float64

func (a *rgbSum) add(c math3d.Vec3) {
	a[0] += float64(c.X)
	a[1] += float64(c.Y)
	a[2] += float64(c.Z)
}

func (a *rgbSum) mean(n float64) math3d.Vec3 {
	return math3d.Vec3{X: float32(a[0] / n), Y: float32(a[1] / n), Z: float32(a[2] / n)}
}

// passSources is where a contribution comes from before the path's throughput and clamps apply: how much of it each lobe of the first surface and each light group gives. Only the proportions matter.
type passSources struct {
	kinds  [passKinds]math3d.Vec3
	groups []groupLight
}

type groupLight struct {
	group int32
	c     math3d.Vec3
}

func (s *passSources) add(kind passKind, group int32, c math3d.Vec3) {
	s.kinds[kind] = s.kinds[kind].Add(c)
	s.addGroup(group, c)
}

func (s *passSources) addGroup(group int32, c math3d.Vec3) {
	for i := range s.groups {
		if s.groups[i].group == group {
			s.groups[i].c = s.groups[i].c.Add(c)
			return
		}
	}
	s.groups = append(s.groups, groupLight{group, c})
}

func (s *passSources) clear() {
	s.kinds, s.groups = [passKinds]math3d.Vec3{}, s.groups[:0]
}

// idCount counts the samples of a pixel that saw an object or material.
type idCount struct {
	id    int32
	count int
}

// passPixel records the passes of one pixel at a time. The tracer reports where light comes from (emits, sky, sampled and the like) just before it adds that light to the sample (added), which divides what was added, clamps included, in the same proportions. All methods do nothing on a nil receiver, which is what a tracer without passes has; none draws a random number.
//
// The methods that do arithmetic on what the tracer passes them are not inlined and take the factors of a product rather than the product: a value the tracer shared with them could change how the compiler fuses its arithmetic, and so the bits of every render.
type passPixel struct {
	film  *passFilm
	light bool
	// sources belong to the light added next, and later to the light added after that, for the two terms emittersAlong returns together.
	sources, later passSources
	// scattered tells that the path has left the first surface, and share how much of its light each lobe there carries.
	scattered bool
	share     [lobePasses]math3d.Vec3

	direct, indirect, color [lobePasses]rgbSum
	emission, environment   rgbSum
	groups                  []rgbSum

	// moved marks a camera that moves while the shutter is open, and eye and forward are its position and direction for the current path.
	moved        bool
	eye, forward math3d.Vec3

	surfaces                 int
	depth                    float64
	uv                       [2]float64
	normal, position, albedo rgbSum
	objects, materials       []idCount

	// denoise records PassDenoise, nil without it.
	denoise *guidePixel
}

// restart begins a new camera path.
func (p *passPixel) restart() {
	if p != nil {
		p.scattered = false
		p.sources.clear()
		p.later.clear()
		p.denoise.restart()
	}
}

// added divides c, light the path just added to its sample, among the passes; indirect tells whether it scattered more than once.
func (p *passPixel) added(c math3d.Vec3, indirect bool) {
	if p != nil && p.light {
		p.divide(c, indirect)
	}
}

func (p *passPixel) divide(c math3d.Vec3, indirect bool) {
	src := &p.sources
	if c != (math3d.Vec3{}) {
		p.denoise.add(c, &src.kinds)
		lobes := &p.direct
		if indirect {
			lobes = &p.indirect
		}
		if p.scattered {
			for k := range p.share {
				lobes[k].add(mulVec3(c, p.share[k]))
			}
		} else {
			var sum math3d.Vec3
			for _, k := range src.kinds {
				sum = sum.Add(k)
			}
			for k := range src.kinds {
				part := mulVec3(c, proportion(src.kinds[k], sum, k == int(emissionPass)))
				switch passKind(k) {
				case emissionPass:
					p.emission.add(part)
				case environmentPass:
					p.environment.add(part)
				default:
					lobes[k].add(part)
				}
			}
		}
		if p.film.groups > 0 {
			var sum math3d.Vec3
			for i := range src.groups {
				sum = sum.Add(src.groups[i].c)
			}
			for i := range src.groups {
				p.groups[src.groups[i].group].add(mulVec3(c, proportion(src.groups[i].c, sum, i == 0)))
			}
		}
	}
	src.clear()
	p.sources, p.later = p.later, p.sources
}

// proportion returns part / sum per channel. Where the sources give nothing to divide by, the whole goes to the part marked first.
func proportion(part, sum math3d.Vec3, first bool) math3d.Vec3 {
	ratio := func(a, b float32) float32 {
		if b > 0 && isFinite32(b) {
			return a / b
		}
		if first {
			return 1
		}
		return 0
	}
	return math3d.Vec3{X: ratio(part.X, sum.X), Y: ratio(part.Y, sum.Y), Z: ratio(part.Z, sum.Z)}
}

// discard drops the sources of light that the path will not add.
func (p *passPixel) discard() {
	if p != nil {
		p.sources.clear()
	}
}

// emits reports the light that mesh mat emits at tc.
func (p *passPixel) emits(rt *rayTracer, mat int, tc *texCoord) {
	if p != nil && p.light {
		e := rt.emission(mat, tc)
		p.sources.add(emissionPass, p.film.meshGroup[mat], e)
		p.denoise.glows(e)
	}
}

// shows reports the color of an unlit surface.
func (p *passPixel) shows(rt *rayTracer, hit *Hit, tri *bvhTriangle) {
	if p != nil && p.light {
		p.sources.add(emissionPass, p.film.meshGroup[hit.MatIdx], rt.unlitRadiance(hit, tri))
	}
}

// sky reports light from the environment.
func (p *passPixel) sky() {
	if p != nil && p.light {
		p.sources.add(environmentPass, p.film.skyGroup, math3d.Vec3One())
		p.denoise.glows(math3d.Vec3One())
	}
}

// skyDiffused reports light from the environment that a random walk under the first surface brings back out of it, while other lobes of that surface still have to be sampled.
func (p *passPixel) skyDiffused() {
	if p != nil && p.light {
		p.sources.add(diffusePass, p.film.skyGroup, math3d.Vec3One())
	}
}

// reaches reports the light of area light i, of color c times k, that a scattered path runs into.
//
//go:noinline
func (p *passPixel) reaches(i int, c math3d.Vec3, k float32) {
	if p != nil && p.light {
		p.sources.addGroup(p.film.lightGroup[i], c.Scale(k))
	}
}

// reachesThrough is reaches for light c that a transmittance dims on the way.
//
//go:noinline
func (p *passPixel) reachesThrough(i int, c, transmittance math3d.Vec3) {
	if p != nil && p.light {
		p.sources.addGroup(p.film.lightGroup[i], mulVec3(c, transmittance))
	}
}

// reachesEmitter reports the light e, dimmed by a transmittance, of the emissive mesh mat that a scattered path runs into. The path adds it after the light of the area lights.
//
//go:noinline
func (p *passPixel) reachesEmitter(mat int, e, transmittance math3d.Vec3) {
	if p != nil && p.light {
		p.later.addGroup(p.film.meshGroup[mat], mulVec3(e, transmittance))
	}
}

// sampled reports the light lc of light i that a surface scatters toward v from direction l with BSDF f, cut being the light's SpecularCut, which f already leaves out.
//
//go:noinline
func (p *passPixel) sampled(i int, f, lc math3d.Vec3, cut float32, n, fn, v, l math3d.Vec3, s *surface, ms *microsurface) {
	if p != nil && p.light {
		p.scatters(p.film.lightGroup[i], mulVec3(f, lc), f, 0, cut, n, fn, v, l, s, ms)
	}
}

// sampledEmitter is sampled for the light em of emissive triangle tri.
//
//go:noinline
func (p *passPixel) sampledEmitter(tri *bvhTriangle, f, em, n, fn, v, l math3d.Vec3, s *surface, ms *microsurface) {
	if p != nil && p.light {
		p.scatters(p.film.meshGroup[tri.matIdx], clampRadiance(mulVec3(f, em)), f, tri.hidden, 0, n, fn, v, l, s, ms)
	}
}

// sampledSky is sampled for light c of the environment, which the lobes in hidden do not scatter.
//
//go:noinline
func (p *passPixel) sampledSky(f, c math3d.Vec3, hidden scenemodel.RayKinds, n, fn, v, l math3d.Vec3, s *surface, ms *microsurface) {
	if p != nil && p.light {
		p.scatters(p.film.skyGroup, c, f, hidden, 0, n, fn, v, l, s, ms)
	}
}

// photon reports the light that caustic photon idx of cm, weighted by kernel, scatters toward v with BSDF f.
//
//go:noinline
func (p *passPixel) photon(cm *causticMap, idx uint32, f math3d.Vec3, kernel float32, n, fn, v math3d.Vec3, s *surface, ms *microsurface) {
	if p == nil || !p.light {
		return
	}
	ph := &cm.photons[idx]
	total := f
	if ms != nil {
		total = ms.evalCos(ph.wi)
	}
	p.scatters(p.film.lightGroup[cm.lights[idx]], mulVec3(f, ph.flux.Scale(kernel)), total, 0, 0, n, fn, v, ph.wi, s, ms)
}

// scatters reports light c of a group that a surface scatters toward v from l, f being its BSDF there. hidden are the kinds of rays that do not see the source, whose lobes give nothing of f (see seenLobes), and cut is the SpecularCut of the source.
func (p *passPixel) scatters(group int32, c, f math3d.Vec3, hidden scenemodel.RayKinds, cut float32, n, fn, v, l math3d.Vec3, s *surface, ms *microsurface) {
	if p.scattered && !p.guiding() {
		p.sources.addGroup(group, c)
		return
	}
	var diffuse math3d.Vec3
	switch {
	case hidden&scenemodel.RayGlossy != 0:
		diffuse = math3d.Vec3One()
	case hidden&scenemodel.RayDiffuse != 0:
	case ms != nil:
		diffuse = ms.diffuseShare(f, l)
	default:
		diffuse = s.diffuseShare(n, fn, v, l)
		if cut > 0 {
			diffuse = proportion(diffuse, uncutShare(cut, diffuse), false)
		}
	}
	p.sources.kinds[diffusePass] = p.sources.kinds[diffusePass].Add(mulVec3(c, diffuse))
	p.sources.kinds[glossyPass] = p.sources.kinds[glossyPass].Add(mulVec3(c, math3d.Vec3One().Sub(diffuse)))
	p.sources.addGroup(group, c)
}

// leaves reports that the path leaves the surface at a front-face hit along dir, sampled from a diffuse lobe or another. refracted tells a refraction from a subsurface lobe among the directions below fn, and may be set for others. At the first surface it settles which lobes carry the rest of the path. A direction that several lobes could have sampled carries the light of each, as its throughput does; a microsurface weighs only the lobe it sampled.
//
//go:noinline
func (p *passPixel) leaves(s *surface, ms *microsurface, n, fn, v, dir math3d.Vec3, diffuse, refracted bool) {
	if p == nil || (p.scattered && !p.guiding()) {
		return
	}
	if !p.light {
		p.scattered = true
		return
	}
	below := dir.Dot(fn) < 0
	var share [lobePasses]math3d.Vec3
	switch {
	case below && (refracted || (ms != nil && !diffuse)):
		share[transmissionPass] = math3d.Vec3One()
	case ms != nil && diffuse:
		share[diffusePass] = math3d.Vec3One()
	case ms != nil:
		share[glossyPass] = math3d.Vec3One()
	default:
		d := s.diffuseShare(n, fn, v, dir)
		share[diffusePass], share[glossyPass] = d, math3d.Vec3One().Sub(d)
	}
	p.denoise.leaves(share[diffusePass], below)
	if !p.scattered {
		p.scattered, p.share = true, share
	}
}

// guiding tells that the path has yet to leave the surface PassDenoise describes.
func (p *passPixel) guiding() bool {
	return p.denoise != nil && !p.denoise.left
}

// willRefract tells whether rayTracer.scatter, called next with rng, refracts into a surface without a microsurface, whose reflections all stay outside it. scatter does not say so itself, because returning it would change how the compiler fuses its arithmetic.
func (p *passPixel) willRefract(s *surface, ms *microsurface, rng *texelRNG) bool {
	if p == nil || ms != nil {
		return false
	}
	next := *rng
	return next.float32() < s.pTrans
}

// carries settles that the rest of the path is light of one lobe of the first surface, unless it has left that already.
func (p *passPixel) carries(k passKind) {
	if p == nil {
		return
	}
	var share math3d.Vec3
	if k == diffusePass {
		share = math3d.Vec3One()
	}
	p.denoise.leaves(share, k == transmissionPass)
	if !p.scattered {
		p.carry(k)
	}
}

func (p *passPixel) carry(k passKind) {
	p.scattered = true
	p.share = [lobePasses]math3d.Vec3{}
	p.share[k] = math3d.Vec3One()
}

// leavesSolid reports that the path goes on along dir from the inside of a transmissive solid, fn being the side it is on.
//
//go:noinline
func (p *passPixel) leavesSolid(dir, fn math3d.Vec3) {
	if dir.Dot(fn) < 0 {
		p.carries(transmissionPass)
	} else {
		p.carries(glossyPass)
	}
}

// surface records the first surface of a camera path: its data, and the color of its lobes for what the effect surfaces before it let through.
//
//go:noinline
func (p *passPixel) surface(hit *Hit, sp *shadingPoint, s *surface, ndotv float32, throughput math3d.Vec3, last bool) {
	if p == nil {
		return
	}
	p.denoise.surface(hit, sp, s, ndotv, last)
	if p.scattered {
		return
	}
	p.record(hit, sp.n, sp.base)
	if p.light {
		p.addColor(s, ndotv, throughput)
	}
}

// unlit is surface for an unlit one.
func (p *passPixel) unlit(rt *rayTracer, hit *Hit, tri *bvhTriangle) {
	if p == nil || (p.scattered && !p.guiding()) {
		return
	}
	tc := rt.hitTexCoord(hit, tri)
	c := rt.texturedBase(hit, tri, &tc)
	p.denoise.unlit(hit, c)
	if !p.scattered {
		p.record(hit, hit.Normal, c)
	}
}

// inside is surface for the inner side of a transmissive solid that holds the camera.
//
//go:noinline
func (p *passPixel) inside(rt *rayTracer, hit *Hit, tri *bvhTriangle, ndotv float32, throughput math3d.Vec3) {
	if p == nil {
		return
	}
	p.denoise.inside(hit, &rt.materials[hit.MatIdx])
	if p.scattered {
		return
	}
	tc := rt.hitTexCoord(hit, tri)
	p.record(hit, hit.Normal, rt.texturedBase(hit, tri, &tc))
	f := fresnelDielectric(ndotv, 1/effectiveIOR(rt.materials[hit.MatIdx].IOR))
	p.color[glossyPass].add(throughput.Scale(f))
	p.color[transmissionPass].add(throughput.Scale(1 - f))
}

// effect records the color of a lit effect surface that the camera sees over what lies behind it.
//
//go:noinline
func (p *passPixel) effect(rt *rayTracer, hit *Hit, tri *bvhTriangle, tc *texCoord, s *surface, ndotv float32, throughput math3d.Vec3) {
	if p == nil || !p.light || p.scattered {
		return
	}
	mat := &rt.materials[hit.MatIdx]
	a := float32(1)
	switch mat.Blend {
	case scenemodel.MaterialBlendAdd:
		a = mat.Alpha
		if cm := rt.mapsFor(hit.MatIdx); cm != nil {
			a = cm.opacity(tc, cm.vertexColor(&rt.triData, tri.origIdx, 1-hit.U-hit.V, hit.U, hit.V).W)
		}
	case scenemodel.MaterialBlendMultiply:
		return
	}
	p.addColor(s, ndotv, throughput.Scale(math3d.Clamp(a, 0, 1)))
}

func (p *passPixel) addColor(s *surface, ndotv float32, weight math3d.Vec3) {
	for k, c := range s.lobeColors(ndotv) {
		p.color[k].add(mulVec3(weight, c))
	}
}

func (p *passPixel) record(hit *Hit, n, base math3d.Vec3) {
	f := p.film
	if !f.data {
		return
	}
	p.surfaces++
	eye, forward := f.eye, f.forward
	if p.moved {
		eye, forward = p.eye, p.forward
	}
	p.depth += float64(hit.Pos.Sub(eye).Dot(forward))
	p.normal.add(n)
	p.position.add(hit.Pos)
	p.albedo.add(base)
	p.uv[0] += float64(hit.UV0.X)
	p.uv[1] += float64(hit.UV0.Y)
	if f.objectOfMesh != nil {
		p.objects = countID(p.objects, f.objectOfMesh[hit.MatIdx])
	}
	if f.materialsOfMesh != nil {
		p.materials = countID(p.materials, f.materialsOfMesh[hit.MatIdx])
	}
}

func countID(ids []idCount, id int32) []idCount {
	for i := range ids {
		if ids[i].id == id {
			ids[i].count++
			return ids
		}
	}
	return append(ids, idCount{id, 1})
}

// mostSeen returns the id counted most often, the smallest of equals, or -1 for none.
func mostSeen(ids []idCount) int32 {
	best := idCount{id: -1}
	for _, c := range ids {
		if c.count > best.count || (c.count == best.count && c.id < best.id) {
			best = c
		}
	}
	return best.id
}

// resolve stores the passes of a pixel that took the given number of samples and starts the next.
func (p *passPixel) resolve(pixel, samples int) {
	if p == nil {
		return
	}
	p.store(pixel, float64(samples))
	p.denoise.resolve(p.film.out.Denoise, pixel, samples)
	*p = passPixel{film: p.film, light: p.light, denoise: p.denoise, sources: p.sources, later: p.later, groups: p.groups, objects: p.objects[:0], materials: p.materials[:0]}
	clear(p.groups)
}

func (p *passPixel) store(pixel int, n float64) {
	out := p.film.out
	for k, lobe := range [lobePasses]*CameraLobePass{&out.Diffuse, &out.Glossy, &out.Transmission} {
		if lobe.Color == nil {
			continue
		}
		var d, i, c [3]float32
		for ch := range 3 {
			d[ch], i[ch], c[ch] = divideColor(p.direct[k][ch]/n, p.indirect[k][ch]/n, p.color[k][ch]/n)
		}
		lobe.Direct[pixel] = math3d.Vec3{X: d[0], Y: d[1], Z: d[2]}
		lobe.Indirect[pixel] = math3d.Vec3{X: i[0], Y: i[1], Z: i[2]}
		lobe.Color[pixel] = math3d.Vec3{X: c[0], Y: c[1], Z: c[2]}
	}
	if out.Emission != nil {
		out.Emission[pixel] = p.emission.mean(n)
	}
	if out.Environment != nil {
		out.Environment[pixel] = p.environment.mean(n)
	}
	for g := range out.LightGroups {
		out.LightGroups[g][pixel] = p.groups[g].mean(n)
	}
	if out.Ungrouped != nil {
		out.Ungrouped[pixel] = p.groups[p.film.groups].mean(n)
	}
	if !p.film.data {
		return
	}
	hits := float64(p.surfaces)
	out.Coverage[pixel] = float32(hits / n)
	if out.ObjectIndex != nil {
		out.ObjectIndex[pixel] = mostSeen(p.objects)
	}
	if out.MaterialIndex != nil {
		out.MaterialIndex[pixel] = mostSeen(p.materials)
	}
	if p.surfaces == 0 {
		if out.Depth != nil {
			out.Depth[pixel] = float32(math.Inf(1))
		}
		return
	}
	if out.Depth != nil {
		out.Depth[pixel] = float32(p.depth / hits)
	}
	if out.Normal != nil {
		out.Normal[pixel] = p.normal.mean(hits)
	}
	if out.Position != nil {
		out.Position[pixel] = p.position.mean(hits)
	}
	if out.Albedo != nil {
		out.Albedo[pixel] = p.albedo.mean(hits)
	}
	if out.UV != nil {
		out.UV[pixel] = math3d.Vec2{X: float32(p.uv[0] / hits), Y: float32(p.uv[1] / hits)}
	}
}

// divideColor returns a channel's direct and indirect light divided by its color, and that color, or the light itself with a color of 1 when it cannot be divided.
func divideColor(direct, indirect, color float64) (d, i, c float32) {
	c = float32(color)
	if direct == 0 && indirect == 0 {
		return 0, 0, c
	}
	d, i = float32(direct/float64(c)), float32(indirect/float64(c))
	if !(c > 0) || !isFinite32(d) || !isFinite32(i) {
		return float32(direct), float32(indirect), 1
	}
	return d, i, c
}

// lobeColors returns the color of s's diffuse, glossy and transmission lobes. The glossy one is the Fresnel reflectance at the view angle, clearcoat included; the others are the base color each scatters, without what Fresnel takes away, so that they stay as smooth as the texture.
func (s *surface) lobeColors(ndotv float32) [lobePasses]math3d.Vec3 {
	ndotv = math3d.Clamp(ndotv, 1e-4, 1)
	m := &s.pbr
	k := (1 - m.Metallic) * (1 - m.Transmission)
	amount := unitOrZero(m.Subsurface.Amount)
	diffuse := m.BaseColor.Scale(k * (1 - amount))
	if s.randomWalkSub {
		diffuse = diffuse.Add(s.ss.Scale(k * amount))
	} else {
		diffuse = diffuse.Add(s.ss)
	}
	sheen := m.Sheen.Color
	diffuse = diffuse.Add(math3d.Vec3{X: nonNegativeOrZero(sheen[0]), Y: nonNegativeOrZero(sheen[1]), Z: nonNegativeOrZero(sheen[2])})
	coat := m.Clearcoat * schlickScalar(0.04, ndotv)
	glossy := schlick(s.f0, ndotv).Scale(1 - coat).Add(math3d.Vec3One().Scale(coat))
	return [lobePasses]math3d.Vec3{diffusePass: diffuse, glossyPass: glossy, transmissionPass: m.BaseColor.Scale((1 - m.Metallic) * m.Transmission)}
}

// diffuseShare returns how much of the light s sends toward v from l its diffuse, sheen and subsurface lobes give, per channel; the rest is glossy.
func (s *surface) diffuseShare(n, fn, v, l math3d.Vec3) math3d.Vec3 {
	if s.lambertExit || s.matte {
		return math3d.Vec3One()
	}
	var total, glossy math3d.Vec3
	if c := n.Dot(l); c > 0 && s.edge.over(n, fn, l) {
		total = render3d.EvaluatePBR(n, v, l, s.pbr).Scale(c)
		glossy = s.evalGlossy(n, v, l).Scale(c)
	}
	if s.pSub > 0 && !s.randomWalkSub {
		total = s.evalCos(n, fn, v, l)
	}
	share := func(g, t float32) float32 {
		if !(t > 0) {
			return 0
		}
		return math3d.Clamp(1-g/t, 0, 1)
	}
	return math3d.Vec3{X: share(glossy.X, total.X), Y: share(glossy.Y, total.Y), Z: share(glossy.Z, total.Z)}
}

// evalGlossy is evalReflect with the specular and clearcoat lobes alone: a fully transmissive base has no diffuse lobe. A sheen layer also dims the base by its brightest channel, so each channel is read under a sheen of that brightness in another channel.
func (s *surface) evalGlossy(n, v, l math3d.Vec3) math3d.Vec3 {
	m := s.pbr
	m.Transmission = 1
	c := m.Sheen.Color
	top := max(nonNegativeOrZero(c[0]), nonNegativeOrZero(c[1]), nonNegativeOrZero(c[2]))
	m.Sheen.Color = [3]float32{top, 0, 0}
	out := render3d.EvaluatePBR(n, v, l, m)
	if top > 0 {
		m.Sheen.Color = [3]float32{0, top, 0}
		out.X = render3d.EvaluatePBR(n, v, l, m).X
	}
	return out
}

// diffuseShare is surface.diffuseShare for f, the light ms sends back from l, random walk included.
func (ms *microsurface) diffuseShare(f, l math3d.Vec3) math3d.Vec3 {
	c := ms.diffuseCos(l)
	if !(c > 0) {
		return math3d.Vec3{}
	}
	d, _ := pbrLobes(ms.nd, ms.v, l, &ms.sp.pbr)
	share := func(d, f float32) float32 {
		if !(f > 0) {
			return 0
		}
		return math3d.Clamp(d/f, 0, 1)
	}
	return math3d.Vec3{X: share(d.X*c, f.X), Y: share(d.Y*c, f.Y), Z: share(d.Z*c, f.Z)}
}
