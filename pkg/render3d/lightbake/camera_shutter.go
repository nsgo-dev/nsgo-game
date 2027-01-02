package lightbake

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"math"
	"reflect"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

const (
	// DefaultShutterSteps is the number of poses a CameraShutter whose Steps is 0 takes.
	DefaultShutterSteps = 3
	// MaxShutterSteps is the largest number of poses CameraShutter accepts.
	MaxShutterSteps = 129
)

// CameraShutter blurs what moves while the shutter of [RenderCamera] is open. Every camera path gets a moment of its own between Open and Close and sees the whole scene there: the camera, the lights, the decals, and every mesh, whether its node moves or its vertices do, shadows and bounced light included. The moments of a pixel's samples are spread evenly over the shutter.
//
// Between two poses a node, whether a mesh's, a light's or a decal's, turns by the shortest rotation about its origin while its position and scale change linearly, and vertices a skin, a morph or a label, sprite or fur turning toward the camera moves go in straight lines. Take enough poses that nothing turns by half a turn or more between two of them, and more where joints swing vertices along an arc. The render costs about the same for any number of poses; only posing the scene and storing deformed vertices grow with them.
//
// Materials, textures, the sky and ambient light keep what they are at the first pose, and a triplanar texture stays on a deforming surface as it lies then. A mesh that appears, disappears or changes its topology, as one a node's visibility or a sprite's frame switches does, changes halfway between the two poses around the switch.
type CameraShutter struct {
	// Open and Close are when the shutter opens and closes, in whatever unit and from whatever origin Pose reads its argument, such as frames from the one being rendered: -0.25 and 0.25 center a 180 degree shutter on it. Close must be after Open.
	Open, Close float64
	// Steps is how many times Pose is called, at even spaces from Open to Close inclusive (default DefaultShutterSteps, 2..MaxShutterSteps).
	Steps int
	// Pose moves the scene being rendered to time and returns the camera then; nil stands for RenderCamera's cam, which Pose may move. RenderCamera calls it Steps times in order of time, on its own goroutine and before it traces anything, and leaves the scene in the last pose.
	Pose func(time float64) (*scene3d.Camera, error)
}

// normalizeShutter checks Shutter and, since only the CPU traces motion, turns the GPU options off with it.
func (o *CameraRenderOptions) normalizeShutter() error {
	s := o.Shutter
	if s == nil {
		return nil
	}
	if math.IsNaN(s.Open) || math.IsInf(s.Open, 0) || math.IsNaN(s.Close) || math.IsInf(s.Close, 0) || !(s.Open < s.Close) || math.IsInf(s.Close-s.Open, 0) {
		return fmt.Errorf("lightbake: camera shutter must open before it closes, at finite times, got %v and %v", s.Open, s.Close)
	}
	if s.Steps != 0 && (s.Steps < 2 || s.Steps > MaxShutterSteps) {
		return fmt.Errorf("lightbake: camera shutter steps %d must be within 2..%d (0 uses the default)", s.Steps, MaxShutterSteps)
	}
	if s.Pose == nil {
		return errors.New("lightbake: camera shutter needs a Pose function")
	}
	if o.Caustics != nil {
		return errors.New("lightbake: cannot combine a camera shutter with caustics, whose photon map holds a single instant")
	}
	o.Hardware, o.GPUDevice, o.GPUWaiter = nil, nil, nil
	o.HardwareShadows, o.HardwareShading, o.HardwareRayQuery = false, false, false
	return nil
}

// cameraCaches holds what the poses of one render share.
type cameraCaches struct {
	textures map[cameraTexKey]*rgbaTexture
	ktx2     map[*scenemodel.Texture]image.Image
	terrains map[*world3d.Heightmap]render3d.Mesh
	// vertices and tangents copy the arrays a drawable's own mesh had at the last pose, keyed by their first element, and are nil without a shutter.
	vertices map[*math3d.Vec3]frozenArray[math3d.Vec3]
	tangents map[*math3d.Vec4]frozenArray[math3d.Vec4]
	// pose counts the poses taken.
	pose int
}

type frozenArray[T any] struct {
	data []T
	pose int
}

func newCameraCaches() *cameraCaches {
	return &cameraCaches{textures: make(map[cameraTexKey]*rgbaTexture), ktx2: make(map[*scenemodel.Texture]image.Image), terrains: make(map[*world3d.Heightmap]render3d.Mesh)}
}

// freeze returns posed, a pose of live, with every vertex array it shares with live replaced by a copy, since Pose may write to it again, as [scenemodel.Built.SimulateTo] does to a cloth's. Poses that leave an array as it was share one copy.
func (c *cameraCaches) freeze(posed render3d.Mesh, live *render3d.Mesh) render3d.Mesh {
	if c.vertices == nil {
		return posed
	}
	posed.Positions = freezeArray(c.vertices, c.pose, posed.Positions, live.Positions)
	posed.Normals = freezeArray(c.vertices, c.pose, posed.Normals, live.Normals)
	posed.Tangents = freezeArray(c.tangents, c.pose, posed.Tangents, live.Tangents)
	return posed
}

func freezeArray[T comparable](frozen map[*T]frozenArray[T], pose int, posed, live []T) []T {
	if len(posed) == 0 || len(live) == 0 || &posed[0] != &live[0] {
		return posed
	}
	f := frozen[&live[0]]
	if f.pose == pose && len(f.data) == len(posed) {
		return f.data
	}
	if !slices.Equal(f.data, posed) {
		f.data = slices.Clone(posed)
	}
	f.pose = pose
	frozen[&live[0]] = f
	return f.data
}

// shutterScene poses built at each of opts.Shutter's steps and returns the scene with its motion, and the camera at the first step.
func shutterScene(built *scenemodel.Built, cam *scene3d.Camera, opts CameraRenderOptions) (*Scene, *scene3d.Camera, error) {
	opts, err := opts.normalized()
	if err != nil {
		return nil, nil, err
	}
	s := opts.Shutter
	steps := s.Steps
	if steps == 0 {
		steps = DefaultShutterSteps
	}
	caches := newCameraCaches()
	caches.vertices, caches.tangents = make(map[*math3d.Vec3]frozenArray[math3d.Vec3]), make(map[*math3d.Vec4]frozenArray[math3d.Vec4])
	scenes, cams := make([]*Scene, steps), make([]scene3d.Camera, steps)
	for k := range steps {
		f := float64(k) / float64(steps-1)
		time := s.Open*(1-f) + s.Close*f
		posed, err := s.Pose(time)
		if err != nil {
			return nil, nil, fmt.Errorf("lightbake: pose the scene at shutter time %v: %w", time, err)
		}
		if posed == nil {
			posed = cam
		}
		cams[k] = *posed
		caches.pose++
		if scenes[k], err = cameraScene(built, &cams[k], caches); err != nil {
			return nil, nil, err
		}
		if err := cameraBillboards(scenes[k], built, &cams[k], opts.Panorama, opts.Hair != nil, caches); err != nil {
			return nil, nil, err
		}
		if opts.Volumes != nil {
			volumes := cameraVolumes(built)
			if k == 0 {
				scenes[0].volumes = freezeVolumes(volumes)
			} else if !reflect.DeepEqual(volumes, scenes[0].volumes) {
				return nil, nil, errors.New("lightbake: a fog volume or smoke domain changes while the shutter is open, which Volumes cannot trace; keep it still in Pose")
			}
		}
	}
	scene, err := mergeSteps(scenes, cams, opts.Panorama)
	return scene, &cams[0], err
}

// meshSource names what a mesh of a RenderCamera scene was made from, so the poses of a shutter can be matched: a part of a drawable, terrain or billboard, and for foliage the instance's own transform.
type meshSource struct {
	owner any
	part  int
	inst  math3d.Mat4
}

// sceneMotion is how a scene changes over the steps of a shutter. The scene it belongs to holds every mesh, light and decal at the first step it exists at.
type sceneMotion struct {
	steps int
	// cams holds the camera at each step, and is nil when it stands still.
	cams []scene3d.Camera
	// meshes holds, for each mesh of the scene, its motion, or nil for one that stands still through the whole shutter.
	meshes []*meshMotion
	// lights and decals hold those that change.
	lights []lightMotion
	decals []decalMotion
}

// meshPose is a mesh at one step.
type meshPose struct {
	world              math3d.Mat4
	positions, normals []math3d.Vec3
	tangents           []math3d.Vec4
}

// meshMotion is a mesh over the steps it exists at with one topology.
type meshMotion struct {
	from, to int
	// poses holds the poses from step from to step to, or a single one while they are all the same.
	poses []meshPose
	movingMesh
}

type lightMotion struct {
	light int
	steps []posedLight
}

// posedLight is a light at one step, with its node's rotation, or the zero Quat for one without a node.
type posedLight struct {
	StaticLight
	rot math3d.Quat
}

// lightSource is what RenderCamera made a light from: the light of the built scene, and its node's rotation.
type lightSource struct {
	light *scenemodel.Light
	rot   math3d.Quat
}

type decalMotion struct {
	// decal is the one the scene's meshes hold.
	decal *cameraDecal
	// steps holds the decal at each step, with no opacity where it does not exist.
	steps []*cameraDecal
}

// mergeSteps returns scenes, which are one scene at even steps through the shutter, seen by cams, as a single scene with its motion. Without any, it is scenes[0] itself.
func mergeSteps(scenes []*Scene, cams []scene3d.Camera, panorama CameraPanorama) (*Scene, error) {
	m := &sceneMotion{steps: len(scenes)}
	out := *scenes[0]
	for k := range cams {
		if err := panorama.checkCamera(&cams[k]); err != nil {
			return nil, err
		}
		if _, ok := cams[k].ViewProj().Inverse(); !ok {
			return nil, errors.New("lightbake: camera view-projection matrix is not invertible")
		}
		if a, b := &cams[max(k, 1)-1].Projection, &cams[k].Projection; *a != *b && (a.Kind != b.Kind || a.HasCustomMatrix || b.HasCustomMatrix) {
			return nil, errors.New("lightbake: the camera's projection kind or custom matrix cannot change while the shutter is open")
		}
		if cams[k].Pos != cams[0].Pos || cams[k].Rot != cams[0].Rot || cams[k].Projection != cams[0].Projection {
			m.cams = cams
		}
	}
	if err := m.mergeMeshes(&out, scenes); err != nil {
		return nil, err
	}
	for _, scene := range scenes {
		if !slices.EqualFunc(scene.furs, out.furs, sameFur) {
			return nil, errors.New("lightbake: fur traced as fibers changes while the shutter is open, which cannot be combined; leave out Hair to blur its ribbons")
		}
		if err := validateLights(scene.Lights); err != nil {
			return nil, err
		}
	}
	m.mergeLights(&out, scenes)
	moving := slices.ContainsFunc(m.meshes, func(mm *meshMotion) bool { return mm != nil })
	if m.cams == nil && !moving && len(m.lights) == 0 && len(m.decals) == 0 {
		return &out, nil
	}
	out.motion = m
	return &out, nil
}

// freezeVolumes returns volumes with copies of their grids, which a smoke domain writes to again when Pose simulates it.
func freezeVolumes(volumes []render3d.FogVolume) []render3d.FogVolume {
	for i := range volumes {
		v := &volumes[i]
		if v.DensityVolume == nil || v.DensityVolume.Grid == nil {
			continue
		}
		density, grid := *v.DensityVolume, *v.DensityVolume.Grid
		grid.Density, grid.Temperature, grid.LightTransmittance = slices.Clone(grid.Density), slices.Clone(grid.Temperature), slices.Clone(grid.LightTransmittance)
		density.Grid = &grid
		v.DensityVolume = &density
	}
	return volumes
}

// sameFur reports whether a and b are the same fibers in the same place.
func sameFur(a, b strandCurves) bool {
	sa, sb := a.strands, b.strands
	return a.world == b.world && a.root == b.root && a.tip == b.tip && a.shadow == b.shadow && a.layer == b.layer && a.rays == b.rays &&
		sa.Segments == sb.Segments && sa.RootWidth == sb.RootWidth && sa.TipWidth == sb.TipWidth && slices.Equal(sa.Points, sb.Points)
}

func (m *sceneMotion) mergeMeshes(out *Scene, scenes []*Scene) error {
	type key struct {
		meshSource
		// n counts the meshes of a step with the same source.
		n int
	}
	out.Meshes = nil
	open := make(map[key]int)
	latest := make([]*StaticMesh, 0, len(scenes[0].Meshes))
	var tracks []*meshMotion
	for k, scene := range scenes {
		seen := make(map[meshSource]int, len(scene.Meshes))
		for i := range scene.Meshes {
			sm := &scene.Meshes[i]
			if sm.World == (math3d.Mat4{}) {
				sm.World = math3d.Mat4Identity()
			}
			if err := sm.Mesh.Validate(); err != nil {
				return fmt.Errorf("lightbake: object %q part %d invalid mesh: %w", sm.Object, sm.Part, err)
			}
			if !mat4IsFinite(sm.World) {
				return fmt.Errorf("lightbake: object %q part %d has a transform that is not finite", sm.Object, sm.Part)
			}
			id := key{sm.source, seen[sm.source]}
			seen[sm.source]++
			pose := meshPose{world: sm.World, positions: sm.Mesh.Positions, normals: sm.Mesh.Normals, tangents: sm.Mesh.Tangents}
			ti, ok := open[id]
			if !ok || tracks[ti].to != k-1 || !sameTopology(latest[ti], sm) {
				open[id] = len(tracks)
				tracks = append(tracks, &meshMotion{from: k, to: k, poses: []meshPose{pose}})
				latest = append(latest, sm)
				out.Meshes = append(out.Meshes, *sm)
				continue
			}
			t := tracks[ti]
			// Share the slices of a mesh that does not deform, so it is stored and searched once.
			prev := &t.poses[len(t.poses)-1]
			same := pose.world == prev.world
			if sameSlice(pose.positions, prev.positions) {
				pose.positions = prev.positions
			} else {
				same = false
			}
			if sameSlice(pose.normals, prev.normals) {
				pose.normals = prev.normals
			} else {
				same = false
			}
			if sameSlice(pose.tangents, prev.tangents) {
				pose.tangents = prev.tangents
			} else {
				same = false
			}
			if len(t.poses) > 1 || !same {
				for len(t.poses) < k-t.from {
					t.poses = append(t.poses, t.poses[0])
				}
				t.poses = append(t.poses, pose)
			}
			t.to, latest[ti] = k, sm
		}
	}
	m.meshes = tracks
	m.mergeDecals(out, scenes)
	for i, t := range tracks {
		if len(t.poses) == 1 && t.from == 0 && t.to == m.steps-1 {
			tracks[i] = nil
		}
	}
	return nil
}

// displaced returns m for meshes, its scene's after displaceScene replaced the displaced ones. Those were diced and displaced in object space at their first step, which holds at every step while only their transform changes; one that deforms is an error.
func (m *sceneMotion) displaced(meshes []StaticMesh) (*sceneMotion, error) {
	out := *m
	out.meshes = slices.Clone(m.meshes)
	for i, mm := range out.meshes {
		sm := &meshes[i]
		if mm == nil || !sm.Material.displaces() {
			continue
		}
		moved := &meshMotion{from: mm.from, to: mm.to, poses: slices.Clone(mm.poses)}
		for k := range moved.poses {
			p, first := &moved.poses[k], &mm.poses[0]
			if !sameSlice(p.positions, first.positions) || !sameSlice(p.normals, first.normals) || !sameSlice(p.tangents, first.tangents) {
				return nil, fmt.Errorf("lightbake: object %q part %d has a displacement map and deforms while the shutter is open, which cannot be combined", sm.Object, sm.Part)
			}
			p.positions, p.normals, p.tangents = sm.Mesh.Positions, sm.Mesh.Normals, sm.Mesh.Tangents
		}
		out.meshes[i] = moved
	}
	return &out, nil
}

func sameSlice[T comparable](a, b []T) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0] || slices.Equal(a, b))
}

// sameTopology reports whether b is a in another pose: only its transform, positions, normals and tangents may differ, and neither may turn inside out.
func sameTopology(a, b *StaticMesh) bool {
	if len(a.Mesh.Positions) != len(b.Mesh.Positions) || len(a.Mesh.Normals) != len(b.Mesh.Normals) || len(a.Mesh.Tangents) != len(b.Mesh.Tangents) {
		return false
	}
	if a.skinMirrored != b.skinMirrored || (a.World.Mat3().Det() < 0) != (b.World.Mat3().Det() < 0) {
		return false
	}
	if !sameSlice(a.Mesh.Indices, b.Mesh.Indices) || !sameSlice(a.Mesh.UVs, b.Mesh.UVs) || !sameSlice(a.Mesh.UV2s, b.Mesh.UV2s) {
		return false
	}
	// A label or sprite shows another text or frame through its image.
	return !a.Material.overlay || sameImage(a.Material.BaseColorTexture, b.Material.BaseColorTexture)
}

func sameImage(a, b image.Image) bool {
	x, okX := a.(*image.NRGBA)
	y, okY := b.(*image.NRGBA)
	if okX && okY {
		return x == y || (x.Rect == y.Rect && x.Stride == y.Stride && bytes.Equal(x.Pix, y.Pix))
	}
	return a == b
}

func (m *sceneMotion) mergeLights(out *Scene, scenes []*Scene) {
	type key struct {
		source *scenemodel.Light
		kind   LightKind
		n      int
	}
	index := make(map[key]int)
	var tracks [][]posedLight
	var on [][]bool
	for k, scene := range scenes {
		seen := make(map[key]int)
		for i, l := range scene.Lights {
			id := key{kind: l.Kind}
			var rot math3d.Quat
			if i < len(scene.lightSources) {
				id.source, rot = scene.lightSources[i].light, scene.lightSources[i].rot
			}
			n := seen[id]
			seen[id]++
			id.n = n
			ti, ok := index[id]
			if !ok {
				ti = len(tracks)
				index[id] = ti
				tracks, on = append(tracks, make([]posedLight, len(scenes))), append(on, make([]bool, len(scenes)))
			}
			tracks[ti][k], on[ti][k] = posedLight{l, rot}, true
		}
	}
	out.Lights = nil
	for i, steps := range tracks {
		// A light fades to nothing toward a step it does not exist at, which gives the shutter as much light as switching it halfway.
		for k := range steps {
			if !on[i][k] {
				steps[k] = steps[nearestStep(on[i], k)]
				steps[k].Intensity = 0
			}
		}
		out.Lights = append(out.Lights, steps[0].StaticLight)
		if slices.ContainsFunc(steps, func(l posedLight) bool { return !sameLight(l.StaticLight, steps[0].StaticLight) }) {
			m.lights = append(m.lights, lightMotion{light: i, steps: steps})
		}
	}
}

// nearestStep returns the step nearest k that on holds, of which there must be one.
func nearestStep(on []bool, k int) int {
	for d := 1; ; d++ {
		if k-d >= 0 && on[k-d] {
			return k - d
		}
		if k+d < len(on) && on[k+d] {
			return k + d
		}
	}
}

func sameLight(a, b StaticLight) bool {
	a.Projector, b.Projector = nil, nil
	return a == b
}

// mergeDecals gives every mesh the decals that reach it at any step and collects those that change.
func (m *sceneMotion) mergeDecals(out *Scene, scenes []*Scene) {
	var nodes []*scene3d.Node
	steps := make(map[*scene3d.Node][]*cameraDecal)
	for k, scene := range scenes {
		// Decals blend in the scene's order, so one that appears later goes where that step has it.
		next := 0
		for _, d := range scene.decals {
			if steps[d.node] == nil {
				nodes = slices.Insert(nodes, next, d.node)
				steps[d.node] = make([]*cameraDecal, len(scenes))
				next++
			} else {
				next = slices.Index(nodes, d.node) + 1
			}
			steps[d.node][k] = d
		}
	}
	if len(nodes) == 0 {
		return
	}
	shown := make(map[*scene3d.Node]*cameraDecal)
	for _, node := range nodes {
		s := steps[node]
		on := make([]bool, len(s))
		for k, d := range s {
			on[k] = d != nil
		}
		moving := false
		for k := range s {
			if !on[k] {
				absent := *s[nearestStep(on, k)]
				absent.opacity = 0
				s[k] = &absent
			}
			a, b := s[0], s[k]
			moving = moving || a.center != b.center || a.invRot != b.invRot || a.invSize != b.invSize || a.opacity != b.opacity
		}
		shown[node] = s[0]
		if moving {
			m.decals = append(m.decals, decalMotion{decal: s[0], steps: s})
		}
	}
	// The meshes of every step are looked up by what they were made from, since a step may lack some.
	reach := make(map[meshSource]map[*scene3d.Node]bool)
	for _, scene := range scenes {
		for i := range scene.Meshes {
			sm := &scene.Meshes[i]
			for _, d := range sm.decals {
				if reach[sm.source] == nil {
					reach[sm.source] = make(map[*scene3d.Node]bool)
				}
				reach[sm.source][d.node] = true
			}
		}
	}
	for i := range out.Meshes {
		sm := &out.Meshes[i]
		sm.decals = nil
		for _, node := range nodes {
			if reach[sm.source][node] {
				sm.decals = append(sm.decals, shown[node])
			}
		}
	}
}

// lerpLight returns the light between a and b at f. One with a node turns as a mesh on the node would.
func lerpLight(a, b *posedLight, f float32) StaticLight {
	l := a.StaticLight
	l.Position = a.Position.Lerp(b.Position, f)
	if a.rot == (math3d.Quat{}) || b.rot == (math3d.Quat{}) {
		l.Direction = slerpDir(a.Direction, b.Direction, f)
		l.Up = slerpDir(a.Up, b.Up, f)
		l.Right = slerpDir(a.Right, b.Right, f)
	} else if a.rot != b.rot {
		turn := a.rot.Slerp(b.rot, f).Mul(a.rot.Conj())
		l.Direction, l.Up, l.Right = turn.RotateVec3(a.Direction), turn.RotateVec3(a.Up), turn.RotateVec3(a.Right)
	}
	if a.Rotation != b.Rotation {
		l.Rotation = a.Rotation.Slerp(b.Rotation, f)
	}
	l.Color = a.Color.Lerp(b.Color, f)
	l.Intensity = math3d.Lerp(a.Intensity, b.Intensity, f)
	l.InnerConeAngle = math3d.Lerp(a.InnerConeAngle, b.InnerConeAngle, f)
	l.OuterConeAngle = math3d.Lerp(a.OuterConeAngle, b.OuterConeAngle, f)
	l.Width = math3d.Lerp(a.Width, b.Width, f)
	l.Height = math3d.Lerp(a.Height, b.Height, f)
	l.Angle = math3d.Lerp(a.Angle, b.Angle, f)
	l.Radius = math3d.Lerp(a.Radius, b.Radius, f)
	l.SpecularCut = math3d.Lerp(a.SpecularCut, b.SpecularCut, f)
	if a.Spread != b.Spread {
		l.Spread = math3d.Lerp(a.fullSpread(), b.fullSpread(), f)
	}
	if a.Range > 0 && b.Range > 0 {
		l.Range = math3d.Lerp(a.Range, b.Range, f)
	} else if f >= 0.5 {
		// 0 is a light without a range, which nothing leads to.
		l.Range = b.Range
	}
	return l
}

// fullSpread returns l's Spread with the pi that 0 stands for.
func (l *StaticLight) fullSpread() float32 {
	if l.Spread == 0 {
		return math.Pi
	}
	return l.Spread
}

// slerpDir turns direction a toward b by the fraction f of the angle between them.
func slerpDir(a, b math3d.Vec3, f float32) math3d.Vec3 {
	if a == b {
		return a
	}
	la, lb := a.Len(), b.Len()
	if !(la > 0) || !(lb > 0) {
		return a.Lerp(b, f)
	}
	ua, ub := a.Scale(1/la), b.Scale(1/lb)
	sin, cos := float64(ua.Cross(ub).Len()), float64(ua.Dot(ub))
	if sin < 1e-3 {
		return a.Lerp(b, f)
	}
	angle := math.Atan2(sin, cos)
	return ua.Scale(float32(math.Sin(angle*float64(1-f)) / sin)).Add(ub.Scale(float32(math.Sin(angle*float64(f)) / sin))).Scale(math3d.Lerp(la, lb, f))
}

// lerpDecal returns the decal between a and b at f.
func lerpDecal(a, b *cameraDecal, f float32) cameraDecal {
	d := *a
	d.center = a.center.Lerp(b.center, f)
	d.invRot = a.invRot.Slerp(b.invRot, f)
	size := func(a, b float32) float32 { return 1 / math3d.Lerp(1/a, 1/b, f) }
	d.invSize = math3d.Vec3{X: size(a.invSize.X, b.invSize.X), Y: size(a.invSize.Y, b.invSize.Y), Z: size(a.invSize.Z, b.invSize.Z)}
	rot := d.invRot.Conj()
	d.value.Transform.Rot = rot
	d.negForward = rot.RotateVec3(math3d.Vec3UnitZ()).Norm()
	d.tangent = rot.RotateVec3(math3d.Vec3UnitX()).Norm()
	d.opacity = math3d.Lerp(a.opacity, b.opacity, f)
	return d
}
