package launcher

import (
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const kilnViewportDepthFormat = gpu.FormatDepth24Plus

// kilnScene3D holds the real compiled `scenemodel.Built` 3D scene loaded from a `.scene.yaml` file on disk, along with a matte-clay clone for Clay shading and default camera framing.
type kilnScene3D struct {
	gen       uint64
	scenePath string
	world     *scene3d.Scene
	built     *scenemodel.Built
	clayWorld *scene3d.Scene
	clayBuilt *scenemodel.Built

	hasSceneCam   bool
	defaultTarget math3d.Vec3
	defaultYaw    float32
	defaultPitch  float32
	defaultDist   float32
	defaultFOV    float32

	sceneCenter math3d.Vec3
	sceneRadius float32
	triCount    int
	meshCount   int
}

// extractKilnMaterialsFromBuilt extracts real PBR materials (such as those embedded inside a glTF `.glb` model) for display in the Kiln Materials inspector panel.
func extractKilnMaterialsFromBuilt(built *scenemodel.Built) []KilnMaterial {
	if built == nil {
		return nil
	}
	seen := map[uint32]bool{}
	var out []KilnMaterial
	idx := 0
	for _, dr := range built.Drawables {
		if dr == nil {
			continue
		}
		for _, p := range dr.Parts {
			if seen[p.MaterialID] {
				continue
			}
			seen[p.MaterialID] = true
			idx++
			bc := p.Material.BaseColor
			r := clampByte(linearToSRGB(bc.X) * 255)
			g := clampByte(linearToSRGB(bc.Y) * 255)
			b := clampByte(linearToSRGB(bc.Z) * 255)
			hex := uint32(r)<<16 | uint32(g)<<8 | uint32(b)
			hexStr := fmt.Sprintf("#%02X%02X%02X", r, g, b)
			name := dr.Object
			if dr.Node != nil && dr.Node.Name != "" {
				name = dr.Node.Name
			}
			if name == "" {
				name = fmt.Sprintf("Material %d", idx)
			}
			out = append(out, KilnMaterial{
				ID:        fmt.Sprintf("gltf-mat-%d", p.MaterialID),
				Name:      name,
				BaseColor: hexStr,
				ColorHex:  hex,
				Roughness: fmt.Sprintf("%.2f", p.Material.Roughness),
				Metallic:  fmt.Sprintf("%.2f", p.Material.Metallic),
			})
		}
	}
	return out
}

func linearToSRGB(v float32) float32 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	if v <= 0.0031308 {
		return v * 12.92
	}
	return float32(1.055*math.Pow(float64(v), 1.0/2.4) - 0.055)
}

func clampByte(v float32) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(math.Round(float64(v)))
}

// decodeKilnKTX2Textures decodes embedded KTX2 textures to RGBA8 images so GPU upload uses uncompressed RGBA8 identically to scenemodel.RenderImage across all GPU backends.
func decodeKilnKTX2Textures(built *scenemodel.Built) {
	if built == nil {
		return
	}
	seen := map[*scenemodel.Texture]bool{}
	decode := func(t *scenemodel.Texture) {
		if t == nil || seen[t] || t.KTX2 == nil || len(t.KTX2.Bytes) == 0 {
			return
		}
		seen[t] = true
		var img *image.NRGBA
		if kt, err := ktx2.Decode(t.KTX2.Bytes); err == nil && kt != nil && len(kt.Levels) > 0 {
			if kt.Format == ktx2.FormatUASTC {
				if bc7Lvl, berr := kt.TranscodeLevel(0, ktx2.FormatBC7); berr == nil {
					tmp := &ktx2.Texture{
						Width:  bc7Lvl.Width,
						Height: bc7Lvl.Height,
						Format: ktx2.FormatBC7,
						SRGB:   kt.SRGB,
						Levels: []ktx2.Level{bc7Lvl},
					}
					if dec, derr := tmp.DecodeLevelRGBA(0); derr == nil && dec != nil {
						img = dec
					}
				}
			}
			if img == nil {
				img, _ = kt.DecodeLevelRGBA(0)
			}
		}
		if img != nil {
			t.Image = img
			t.KTX2 = nil
			t.Mipmaps = false
			t.Sampler.MipmapFilter = gpu.FilterNearest
		}
	}
	for _, dr := range built.Drawables {
		if dr == nil {
			continue
		}
		for i := range dr.Parts {
			m := &dr.Parts[i].Material
			decode(m.BaseColorTexture)
			decode(m.MetallicRoughnessTexture)
			decode(m.RoughnessTexture)
			decode(m.NormalTexture)
			decode(m.OcclusionTexture)
			decode(m.EmissiveTexture)
			decode(m.TransmissionTexture)
		}
	}
}

// resolveKilnAssetRoot finds the filesystem root against which `model:` and `material:` paths in scenePath resolve (either scenePath's directory or its parent project directory).
func resolveKilnAssetRoot(scenePath string) string {
	dir := filepath.Dir(scenePath)
	parent := filepath.Dir(dir)
	for _, sub := range []string{"materials", "models", "assets"} {
		if st, err := os.Stat(filepath.Join(dir, sub)); err == nil && st.IsDir() {
			return dir
		}
	}
	for _, sub := range []string{"materials", "models", "assets"} {
		if st, err := os.Stat(filepath.Join(parent, sub)); err == nil && st.IsDir() {
			return parent
		}
	}
	return dir
}

// cloneKilnClayBuilt creates a lightweight matte-clay view of `src` by copying Drawables/Parts metadata and replacing PBR surface materials while sharing the already-built triangle meshes and scene graph, avoiding a redundant second `scenemodel.Build` pass.
func cloneKilnClayBuilt(src *scenemodel.Built) *scenemodel.Built {
	if src == nil {
		return nil
	}
	cp := *src
	clayColor := math3d.Vec4{X: 0.72, Y: 0.74, Z: 0.78, W: 1}
	cp.Drawables = make([]*scenemodel.Drawable, len(src.Drawables))
	for i, dr := range src.Drawables {
		if dr == nil {
			continue
		}
		dcp := *dr
		dcp.Parts = make([]scenemodel.Part, len(dr.Parts))
		for j, p := range dr.Parts {
			m := &p.Material
			m.BaseColor = clayColor
			m.BaseColorTexture = nil
			m.Metallic = 0
			m.Roughness = 0.86
			m.Emissive = math3d.Vec3{}
			m.EmissiveTexture = nil
			m.Clearcoat = 0
			m.Unlit = false
			m.MetallicRoughnessTexture = nil
			m.RoughnessTexture = nil
			m.NormalTexture = nil
			m.OcclusionTexture = nil
			m.Transmission = 0
			m.TransmissionTexture = nil
			m.Sheen = render3d.SheenFeature{}
			m.Subsurface = render3d.SubsurfaceFeature{}
			p.VertexColors = nil
			dcp.Parts[j] = p
		}
		cp.Drawables[i] = &dcp
	}
	return &cp
}

type kilnSceneBundle struct {
	absPath string
	modTime int64
	size    int64
	nodes   []KilnNode
	mats    []KilnMaterial
	issues  []string
	s3d     *kilnScene3D
}

var (
	kilnSceneCacheMu  sync.Mutex
	kilnSceneCache    = map[string]*kilnSceneBundle{}
	kilnSceneCacheGen uint64
)

func lookupKilnSceneBundleCache(scenePath string) (*kilnSceneBundle, bool) {
	absPath := expandHome(scenePath)
	st, err := os.Stat(absPath)
	if err != nil {
		return nil, false
	}
	kilnSceneCacheMu.Lock()
	defer kilnSceneCacheMu.Unlock()
	if b, ok := kilnSceneCache[absPath]; ok && b.size == st.Size() && b.modTime == st.ModTime().UnixNano() {
		return b, true
	}
	return nil, false
}

func loadKilnSceneBundle(scenePath string) (*kilnSceneBundle, error) {
	if b, ok := lookupKilnSceneBundleCache(scenePath); ok {
		return b, nil
	}
	absPath := expandHome(scenePath)
	st, _ := os.Stat(absPath)
	nodes, mats, issues, err := loadKilnSceneWithChecks(absPath)
	if err != nil {
		return nil, err
	}
	kilnSceneCacheMu.Lock()
	kilnSceneCacheGen++
	gen := kilnSceneCacheGen
	kilnSceneCacheMu.Unlock()

	s3d, _ := loadKilnScene3D(absPath, gen)
	if s3d != nil && s3d.built != nil && len(mats) == 1 && mats[0].ID == "default" {
		if extracted := extractKilnMaterialsFromBuilt(s3d.built); len(extracted) > 0 {
			mats = extracted
		}
	}
	b := &kilnSceneBundle{
		absPath: absPath,
		nodes:   nodes,
		mats:    mats,
		issues:  issues,
		s3d:     s3d,
	}
	if st != nil {
		b.size = st.Size()
		b.modTime = st.ModTime().UnixNano()
		kilnSceneCacheMu.Lock()
		if len(kilnSceneCache) >= 12 {
			clear(kilnSceneCache)
		}
		kilnSceneCache[absPath] = b
		kilnSceneCacheMu.Unlock()
	}
	return b, nil
}

// loadKilnScene3D parses and builds a real 3D scene from a `.scene.yaml` file on disk using `sceneformat.LoadFile` and `scenemodel.Build`. Returns nil (without error) when the scene has no 3D drawables (e.g. a 2D-only scene), so the caller can fall back cleanly.
func loadKilnScene3D(scenePath string, gen uint64) (*kilnScene3D, error) {
	absPath := expandHome(scenePath)
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return nil, err
	}
	doc, err := sceneformat.ParseWith(raw, sceneformat.ParseOptions{File: absPath})
	if err != nil {
		return nil, err
	}
	assetRoot := resolveKilnAssetRoot(absPath)
	assets := scenemodel.NewAssets(os.DirFS(assetRoot))

	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), assets)
	if err != nil {
		return nil, err
	}
	if len(built.Drawables) == 0 {
		return nil, nil
	}
	// Decode KTX2 textures to RGBA8 on CPU so every GPU backend (including Metal BC7/ASTC paths) displays glTF embedded KTX2 textures with the exact same fidelity as scenemodel.RenderImage.
	decodeKilnKTX2Textures(built)

	// Clone drawables with matte clay materials in memory instead of running a second full CSG/glTF build.
	clayBuilt := cloneKilnClayBuilt(built)
	world.UpdateTransforms()

	s3d := &kilnScene3D{
		gen:        gen,
		scenePath:  absPath,
		world:      world,
		built:      built,
		clayWorld:  world,
		clayBuilt:  clayBuilt,
		defaultFOV: math3d.DegToRad(42),
	}

	minB, maxB, hasBounds := kilnBuiltWorldBounds(built, "")
	if hasBounds {
		s3d.sceneCenter = math3d.Vec3{
			X: (minB.X + maxB.X) * 0.5,
			Y: (minB.Y + maxB.Y) * 0.5,
			Z: (minB.Z + maxB.Z) * 0.5,
		}
		ext := math3d.Vec3{
			X: (maxB.X - minB.X) * 0.5,
			Y: (maxB.Y - minB.Y) * 0.5,
			Z: (maxB.Z - minB.Z) * 0.5,
		}
		s3d.sceneRadius = float32(math.Sqrt(float64(ext.X*ext.X + ext.Y*ext.Y + ext.Z*ext.Z)))
		if s3d.sceneRadius < 0.5 {
			s3d.sceneRadius = 1.5
		}
	} else {
		s3d.sceneCenter = math3d.Vec3{X: 0, Y: 1, Z: 0}
		s3d.sceneRadius = 3.0
	}

	for _, d := range built.Drawables {
		if d.LODLevel() > 0 {
			continue
		}
		for _, p := range d.Parts {
			s3d.meshCount++
			if len(p.Mesh.Indices) > 0 {
				s3d.triCount += len(p.Mesh.Indices) / 3
			} else {
				s3d.triCount += len(p.Mesh.Positions) / 3
			}
		}
	}

	// Default auto-framed orbit camera.
	s3d.defaultTarget = s3d.sceneCenter
	s3d.defaultYaw = 0.58
	s3d.defaultPitch = 0.34
	s3d.defaultDist = s3d.sceneRadius * 2.15
	if s3d.defaultDist < 2.8 {
		s3d.defaultDist = 2.8
	}

	// If the scene authors an active 3D camera, derive initial yaw/pitch/distance from it so Scene Cam matches the rendered thumbnail pixel-for-pixel and Orbit drags smoothly from it.
	if camObj, ok := built.ActiveCameraObject(); ok && camObj != nil && camObj.Node != nil {
		pos := camObj.Node.WorldTransform().Pos
		toCam := pos.Sub(s3d.sceneCenter)
		dist := float32(math.Sqrt(float64(toCam.X*toCam.X + toCam.Y*toCam.Y + toCam.Z*toCam.Z)))
		if dist > 0.25 {
			s3d.hasSceneCam = true
			s3d.defaultTarget = s3d.sceneCenter
			s3d.defaultDist = dist
			s3d.defaultYaw = float32(math.Atan2(float64(toCam.X), float64(toCam.Z)))
			horiz := float32(math.Sqrt(float64(toCam.X*toCam.X + toCam.Z*toCam.Z)))
			s3d.defaultPitch = float32(math.Atan2(float64(toCam.Y), float64(horiz)))
			if camObj.Doc.FOV != nil && *camObj.Doc.FOV > 1 {
				s3d.defaultFOV = math3d.DegToRad(*camObj.Doc.FOV)
			}
		}
	}
	return s3d, nil
}

// kilnBuiltWorldBounds computes the world-space AABB of all drawables (or only those belonging to objectID and its descendants when objectID is non-empty).
func kilnBuiltWorldBounds(built *scenemodel.Built, objectID string) (math3d.Vec3, math3d.Vec3, bool) {
	if built == nil {
		return math3d.Vec3{}, math3d.Vec3{}, false
	}
	var targetNode *scene3d.Node
	if objectID != "" && objectID != "scene" {
		targetNode = built.Objects[objectID]
	}
	first := true
	var minB, maxB math3d.Vec3
	for _, d := range built.Drawables {
		if d == nil || d.Node == nil {
			continue
		}
		if objectID != "" && objectID != "scene" && !kilnDrawableMatches(d, objectID, targetNode) {
			continue
		}
		wm := d.Node.WorldMatrix()
		for _, p := range d.Parts {
			for _, v := range p.Mesh.Positions {
				wp := wm.TransformPoint(v)
				if first {
					minB, maxB, first = wp, wp, false
				} else {
					if wp.X < minB.X {
						minB.X = wp.X
					}
					if wp.Y < minB.Y {
						minB.Y = wp.Y
					}
					if wp.Z < minB.Z {
						minB.Z = wp.Z
					}
					if wp.X > maxB.X {
						maxB.X = wp.X
					}
					if wp.Y > maxB.Y {
						maxB.Y = wp.Y
					}
					if wp.Z > maxB.Z {
						maxB.Z = wp.Z
					}
				}
			}
		}
	}
	return minB, maxB, !first
}

func kilnDrawableMatches(d *scenemodel.Drawable, objectID string, targetNode *scene3d.Node) bool {
	if d.Object == objectID {
		return true
	}
	if d.Node != nil && d.Node.Name == objectID {
		return true
	}
	if targetNode != nil && d.Node != nil {
		for cur := d.Node; cur != nil; cur = cur.Parent() {
			if cur == targetNode {
				return true
			}
		}
	}
	return false
}

// applyKilnIsolation updates node visibility on built so only isolateID (and its subtree) is visible.
func applyKilnIsolation(built *scenemodel.Built, isolateID string) {
	if built == nil {
		return
	}
	var targetNode *scene3d.Node
	if isolateID != "" && isolateID != "scene" {
		targetNode = built.Objects[isolateID]
	}
	// If isolateID matches at least one drawable, hide all non-matching drawables; otherwise (e.g. a light or camera node selected) keep the scene visible.
	matchedAny := false
	if isolateID != "" && isolateID != "scene" {
		for _, d := range built.Drawables {
			if d != nil && kilnDrawableMatches(d, isolateID, targetNode) {
				matchedAny = true
				break
			}
		}
	}
	for _, d := range built.Drawables {
		if d == nil || d.Node == nil {
			continue
		}
		if !matchedAny {
			d.Node.SetVisible(true)
			continue
		}
		d.Node.SetVisible(kilnDrawableMatches(d, isolateID, targetNode))
	}
}

// applyKilnFramePose applies subtle 3D animation for timeline frames (1..24) on known dynamic nodes (pelican wheels, shrine core, drone thrusters) so pressing Play brings the 3D scene to life.
func applyKilnFramePose(s3d *kilnScene3D, built *scenemodel.Built, frame int) {
	if s3d == nil || built == nil {
		return
	}
	t := float32(frame-1) / 24.0
	angle := t * 2.0 * math.Pi
	for _, id := range []string{"rear_wheel", "front_wheel"} {
		if n := built.Objects[id]; n != nil {
			n.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{X: 0, Y: 0, Z: 1}, -angle))
		}
	}
	if helmet := built.Objects["damaged_helmet"]; helmet != nil {
		helmet.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{X: 0, Y: 1, Z: 0}, 0.22+angle))
	}
	if diorama := built.Objects["shrine_diorama"]; diorama != nil {
		if coreNode := diorama.FindByName("ShrineCore"); coreNode != nil {
			coreNode.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{X: 0, Y: 1, Z: 0}, angle))
		}
	}
	if hull := built.Objects["drone_hull"]; hull != nil {
		bob := float32(math.Sin(float64(angle))) * 0.08
		p := hull.Local.Pos
		hull.SetPosition(math3d.Vec3{X: p.X, Y: 1.50 + bob, Z: p.Z})
	}
}

// kilnViewportSnap is a zero-allocation snapshot of the Kiln camera and shading state read on every GPU frame without copying outliner nodes, materials, or output slices.
type kilnViewportSnap struct {
	s3d         *kilnScene3D
	exampleID   string
	shading     string
	camera      string
	azimuth     int
	orbitYaw    float32
	orbitPitch  float32
	orbitDist   float32
	orbitCustom bool
	isolateKey  string
	frame       int
	loading     bool
}

// kilnCameraFor builds the active `scene3d.Camera` for the current viewport size and Kiln state.
func (s3d *kilnScene3D) cameraFor(ks KilnState, w, h float32) *scene3d.Camera {
	return s3d.cameraForSnap(kilnViewportSnap{
		s3d:         s3d,
		exampleID:   ks.ExampleID,
		shading:     ks.Shading,
		camera:      ks.Camera,
		azimuth:     ks.Azimuth,
		orbitYaw:    ks.OrbitYaw,
		orbitPitch:  ks.OrbitPitch,
		orbitDist:   ks.OrbitDist,
		orbitCustom: ks.OrbitCustom,
		isolateKey:  ks.IsolateKey,
		frame:       ks.Frame,
	}, w, h)
}

func (s3d *kilnScene3D) cameraForSnap(ks kilnViewportSnap, w, h float32) *scene3d.Camera {
	aspect := float32(16.0 / 9.0)
	if w > 0 && h > 0 {
		aspect = w / h
	}
	// When using Scene Cam with no isolate, no custom drag, and frame 1, prefer the authored camera directly so the viewport matches the rendered thumbnail pixel-for-pixel.
	if ks.camera == "scene" && ks.isolateKey == "" && !ks.orbitCustom && ks.frame <= 1 && s3d.built != nil {
		if camObj, ok := s3d.built.ActiveCameraObject(); ok && camObj != nil {
			return camObj.SceneCamera(aspect)
		}
	}

	target := s3d.defaultTarget
	dist := s3d.defaultDist
	yaw := s3d.defaultYaw
	pitch := s3d.defaultPitch

	if ks.orbitCustom {
		yaw = ks.orbitYaw
		pitch = ks.orbitPitch
		if ks.orbitDist > 0 {
			dist = ks.orbitDist
		}
	} else if ks.camera == "orbit" {
		yaw = s3d.defaultYaw + float32(ks.azimuth)*math.Pi/180.0
	} else if ks.frame > 1 && ks.exampleID != "pelican" {
		// Gentle 360-degree turntable playback on timeline scrub/play.
		yaw = s3d.defaultYaw + float32(ks.frame-1)/24.0*2.0*math.Pi
	}

	// Auto-frame onto the isolated object when isolation is active.
	if ks.isolateKey != "" && ks.isolateKey != "scene" {
		if minB, maxB, ok := kilnBuiltWorldBounds(s3d.built, ks.isolateKey); ok {
			target = math3d.Vec3{
				X: (minB.X + maxB.X) * 0.5,
				Y: (minB.Y + maxB.Y) * 0.5,
				Z: (minB.Z + maxB.Z) * 0.5,
			}
			ext := math3d.Vec3{
				X: (maxB.X - minB.X) * 0.5,
				Y: (maxB.Y - minB.Y) * 0.5,
				Z: (maxB.Z - minB.Z) * 0.5,
			}
			rad := float32(math.Sqrt(float64(ext.X*ext.X + ext.Y*ext.Y + ext.Z*ext.Z)))
			if rad < 0.25 {
				rad = 0.5
			}
			if !ks.orbitCustom {
				dist = rad * 2.5
				if dist < 1.6 {
					dist = 1.6
				}
			}
		}
	}

	if pitch < -1.35 {
		pitch = -1.35
	}
	if pitch > 1.35 {
		pitch = 1.35
	}
	cosP := float32(math.Cos(float64(pitch)))
	sinP := float32(math.Sin(float64(pitch)))
	sinY := float32(math.Sin(float64(yaw)))
	cosY := float32(math.Cos(float64(yaw)))
	eye := math3d.Vec3{
		X: target.X + dist*cosP*sinY,
		Y: target.Y + dist*sinP,
		Z: target.Z + dist*cosP*cosY,
	}
	cam := scene3d.NewPerspectiveCamera(eye, s3d.defaultFOV, aspect, 0.08, 120)
	cam.LookAt(target, math3d.Vec3{X: 0, Y: 1, Z: 0})
	return cam
}

func kilnDefaultStudioLights() render3d.LightRig {
	return render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.36, Y: 0.40, Z: 0.48}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.48, Y: -0.78, Z: -0.40},
			Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.88},
			Intensity: 3.0,
		}},
	}
}

type kilnGPUFrameKey struct {
	gen       uint64
	shading   string
	camera    string
	azimuth   int
	orbitCust bool
	yawQ      int32
	pitchQ    int32
	distQ     int32
	isolate   string
	frame     int
	w, h      int
}

type kilnGPUScenePair struct {
	lit  *scenemodel.Renderer
	clay *scenemodel.Renderer
	used uint64
}

func (p *kilnGPUScenePair) close() {
	if p == nil {
		return
	}
	if p.lit != nil {
		_ = p.lit.Close()
		p.lit = nil
	}
	if p.clay != nil {
		_ = p.clay.Close()
		p.clay = nil
	}
}

type kilnGPURenderer struct {
	dev      *gpu.Device
	sky      *render3d.SkyboxPipeline
	skyCube  *render3d.GPUCubemap
	skyGroup *gpu.BindGroup

	scenes map[uint64]*kilnGPUScenePair
	useSeq uint64

	lastKey  kilnGPUFrameKey
	hasDrawn bool
}

func newKilnGPURenderer(dev *gpu.Device) (*kilnGPURenderer, error) {
	r := &kilnGPURenderer{
		dev:    dev,
		scenes: make(map[uint64]*kilnGPUScenePair, 6),
	}
	var err error
	if r.sky, err = render3d.NewSkyboxPipeline(nil, dev, render3d.SkyboxPipelineDesc{
		Label:       "launcher.kiln.sky",
		DepthFormat: kilnViewportDepthFormat,
	}); err != nil {
		return nil, err
	}
	cube, err := render3d.GradientSkyCubemap(
		[3]float32{0.18, 0.28, 0.46},
		[3]float32{0.46, 0.54, 0.66},
		[3]float32{0.11, 0.13, 0.18},
		16,
	)
	if err == nil {
		r.skyCube, err = render3d.UploadCubemap(nil, dev, cube, render3d.CubemapUpload{Label: "launcher.kiln.sky"})
	}
	if err == nil {
		r.skyGroup, err = r.sky.BindCubemap(nil, r.skyCube)
	}
	if err != nil {
		r.close()
		return nil, err
	}
	return r, nil
}

func (r *kilnGPURenderer) closeScenes() {
	for id, pair := range r.scenes {
		pair.close()
		delete(r.scenes, id)
	}
	r.hasDrawn = false
}

func (r *kilnGPURenderer) scenePair(gen uint64) *kilnGPUScenePair {
	r.useSeq++
	if p, ok := r.scenes[gen]; ok {
		p.used = r.useSeq
		return p
	}
	// Keep up to 6 uploaded GPU scenes cached so switching between built-in examples is instant.
	const maxCachedGPUScenes = 6
	if len(r.scenes) >= maxCachedGPUScenes {
		var oldestID uint64
		var oldestSeq uint64
		first := true
		for id, p := range r.scenes {
			if first || p.used < oldestSeq {
				oldestID = id
				oldestSeq = p.used
				first = false
			}
		}
		if !first {
			r.scenes[oldestID].close()
			delete(r.scenes, oldestID)
		}
	}
	p := &kilnGPUScenePair{used: r.useSeq}
	r.scenes[gen] = p
	return p
}

func (r *kilnGPURenderer) close() {
	if r == nil {
		return
	}
	r.closeScenes()
	if r.skyGroup != nil {
		_ = r.skyGroup.Close()
		r.skyGroup = nil
	}
	if r.skyCube != nil {
		_ = r.skyCube.Close()
		r.skyCube = nil
	}
	if r.sky != nil {
		_ = r.sky.Close()
		r.sky = nil
	}
}

func (r *kilnGPURenderer) renderFrame(f *gpu.Frame, ks kilnViewportSnap) {
	if r == nil || f == nil {
		return
	}
	w, h := f.Size()
	if w <= 0 || h <= 0 {
		return
	}
	s3d := ks.s3d
	var gen uint64
	if s3d != nil {
		gen = s3d.gen
	}
	key := kilnGPUFrameKey{
		gen:       gen,
		shading:   ks.shading,
		camera:    ks.camera,
		azimuth:   ks.azimuth,
		orbitCust: ks.orbitCustom,
		yawQ:      int32(math.Round(float64(ks.orbitYaw) * 1000)),
		pitchQ:    int32(math.Round(float64(ks.orbitPitch) * 1000)),
		distQ:     int32(math.Round(float64(ks.orbitDist) * 1000)),
		isolate:   ks.isolateKey,
		frame:     ks.frame,
		w:         w,
		h:         h,
	}
	if r.hasDrawn && key == r.lastKey {
		return
	}

	// Wireframe mode or loading placeholder clears the GPU surface to dark viewport tone.
	if s3d == nil || s3d.built == nil || ks.shading == "wire" {
		pass := f.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "launcher.kiln.clear",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x0B0F18)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		if pass != nil {
			pass.End()
		}
		r.lastKey, r.hasDrawn = key, true
		return
	}

	useClay := ks.shading == "clay" && s3d.clayBuilt != nil
	activeBuilt := s3d.built
	activeWorld := s3d.world
	if useClay {
		activeBuilt = s3d.clayBuilt
		activeWorld = s3d.clayWorld
	}

	applyKilnIsolation(activeBuilt, ks.isolateKey)
	applyKilnFramePose(s3d, activeBuilt, ks.frame)
	if activeWorld != nil {
		activeWorld.UpdateTransforms()
	}

	pair := r.scenePair(s3d.gen)
	var activeRenderer *scenemodel.Renderer
	if useClay {
		if pair.clay == nil {
			sr, err := scenemodel.NewRenderer(nil, r.dev, s3d.clayBuilt, scenemodel.RendererOptions{
				Label:       "launcher.kiln.clay",
				DepthFormat: kilnViewportDepthFormat,
			})
			if err != nil {
				return
			}
			pair.clay = sr
		}
		activeRenderer = pair.clay
	} else {
		if pair.lit == nil {
			sr, err := scenemodel.NewRenderer(nil, r.dev, s3d.built, scenemodel.RendererOptions{
				Label:       "launcher.kiln.lit",
				DepthFormat: kilnViewportDepthFormat,
			})
			if err != nil {
				return
			}
			pair.lit = sr
		}
		activeRenderer = pair.lit
	}

	shading := scenemodel.ShadingLit
	if ks.shading == "normal" {
		shading = scenemodel.ShadingNormal
	}
	if err := activeRenderer.SetShading(shading); err != nil {
		return
	}
	activeRenderer.SetViewport(float32(w), float32(h))

	cam := s3d.cameraForSnap(ks, float32(w), float32(h))
	useSceneLights := activeBuilt.HasSceneLighting() && !useClay
	if useSceneLights {
		if _, err := activeRenderer.PrepareScene(cam); err != nil {
			return
		}
		activeRenderer.RecordShadows(f)
	} else {
		if _, err := activeRenderer.Prepare(cam, kilnDefaultStudioLights()); err != nil {
			return
		}
	}

	clearCol := core.RGB(0x141822)
	if ks.shading == "normal" {
		clearCol = core.RGB(0x808080)
	} else if useSceneLights {
		clearCol = activeRenderer.ClearColor(clearCol)
	} else if useClay {
		clearCol = core.RGB(0x232730)
	}

	pass := f.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "launcher.kiln.main",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: clearCol}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	if pass == nil {
		return
	}
	if ks.shading != "normal" {
		if useSceneLights {
			activeRenderer.DrawSky(pass)
		} else if !useClay {
			r.sky.WriteCamera(cam)
			r.sky.Draw(pass, r.skyGroup)
		}
	}
	activeRenderer.Draw(pass)
	pass.End()

	r.lastKey, r.hasDrawn = key, true
}

// kilnGPUViewport mounts a persistent hardware-accelerated 3D `gpu.View` with interactive mouse-drag orbit, wheel zoom, and a transparent `render3d.DebugDraw` overlay for wireframe, perspective grid, world axes, and selected-object bounding boxes.
func kilnGPUViewport(cx *core.Scope, rev *core.Signal[uint64], l *Launcher) core.Node {
	var r *kilnGPURenderer
	gpuActive := core.NewSignal(cx, false)
	// orbitRev updates only the viewport HUD and debug canvas during mouse drag / wheel zoom, avoiding full-application UI tree rebuilds on every pointer-move event.
	orbitRev := core.NewSignal(cx, uint64(0))
	drop := func() {
		if r != nil {
			r.close()
			r = nil
		}
		gpuActive.Set(false)
	}
	cx.Cleanup(drop)

	var dragging bool
	var lastX, lastY float64

	overlayCanvas := core.Canvas{
		TestID: "kiln-viewport-overlay",
		Style: core.Style{
			Width:  core.Pct(100),
			Height: core.Pt(424),
		},
		Draw: func(d *core.Drawing, s core.Size) {
			_ = rev.Get()
			_ = orbitRev.Get()
			ks := l.Kiln()
			s3d := l.KilnScene3D()
			w, h := float32(s.Width), float32(s.Height)
			if w <= 1 || h <= 1 {
				return
			}

			// Fallback when scene has no 3D geometry (2D-only scene) or seeded prototype mode.
			if s3d == nil || s3d.built == nil {
				if l.IsSeeded() || ks.Loading {
					return
				}
				drawKilnRealSceneSchematic(d, ks, w, h)
				return
			}

			// When GPU isn't available (e.g. headless unit tests), draw a clean wireframe preview.
			wireMode := ks.Shading == "wire" || !gpuActive.Get()
			showGrid := ks.Skeleton || wireMode
			selID := ks.SelectedNode.ID
			showSelBox := selID != "" && selID != "scene" && ks.SelectedNode.Kind != "layer"

			if !wireMode && !showGrid && !showSelBox {
				return
			}

			applyKilnIsolation(s3d.built, ks.IsolateKey)
			applyKilnFramePose(s3d, s3d.built, ks.Frame)
			if s3d.world != nil {
				s3d.world.UpdateTransforms()
			}
			cam := s3d.cameraFor(ks, w, h)
			vp := cam.ViewProj()
			bounds := core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: s}

			if wireMode && !gpuActive.Get() {
				d.SetFillColor(core.RGB(0x0B0F18))
				d.FillRect(0, 0, w, h)
			}

			var dd render3d.DebugDraw
			if showGrid {
				gridExtent := s3d.sceneRadius * 1.4
				if gridExtent < 3 {
					gridExtent = 3
				}
				dd.Grid(math3d.Vec3{X: 0, Y: 0, Z: 0}, gridExtent, 12, core.RGBA(0x7DB9FF, 0.22))
				dd.Axes(math3d.Vec3{X: 0, Y: 0.01, Z: 0}, gridExtent*0.35)
			}

			if wireMode {
				wireCol := core.RGBA(0x4ADE80, 0.65)
				selWireCol := core.RGB(0x38BDF8)
				var selNode *scene3d.Node
				if showSelBox {
					selNode = s3d.built.Objects[selID]
				}
				for _, dr := range s3d.built.Drawables {
					if dr == nil || dr.Node == nil || !dr.Node.Visible || dr.LODLevel() > 0 {
						continue
					}
					wm := dr.Node.WorldMatrix()
					col := wireCol
					if showSelBox && kilnDrawableMatches(dr, selID, selNode) {
						col = selWireCol
					}
					for _, p := range dr.Parts {
						pos := p.Mesh.Positions
						idx := p.Mesh.Indices
						if len(idx) >= 3 {
							// Cap edge density on very dense meshes so interactive drag stays 60fps.
							step := 3
							if len(idx) > 9000 {
								step = 6
							}
							for i := 0; i+2 < len(idx); i += step {
								i0, i1, i2 := idx[i], idx[i+1], idx[i+2]
								if int(i0) >= len(pos) || int(i1) >= len(pos) || int(i2) >= len(pos) {
									continue
								}
								a := wm.TransformPoint(pos[i0])
								b := wm.TransformPoint(pos[i1])
								c := wm.TransformPoint(pos[i2])
								dd.Line(a, b, col)
								dd.Line(b, c, col)
								dd.Line(c, a, col)
							}
						}
					}
				}
			}

			if showSelBox {
				if minB, maxB, ok := kilnBuiltWorldBounds(s3d.built, selID); ok {
					dd.AABB(math3d.AABB{Min: minB, Max: maxB}, core.RGB(0x38BDF8))
				}
			}
			dd.Flush(d, vp, bounds)
		},
	}

	interactiveOverlay := core.View{
		TestID: "kiln-viewport-interact",
		Style: core.Style{
			Width:  core.Pct(100),
			Height: core.Pt(424),
			Cursor: core.CursorGrab,
		},
		OnMouseDown: func(ev core.MouseButtonEvent) {
			if ev.Button == core.MouseButtonLeft {
				dragging = true
				lastX, lastY = float64(ev.Position.X), float64(ev.Position.Y)
			}
		},
		OnMouseMove: func(ev core.MouseEvent) {
			if !dragging {
				return
			}
			if ev.PressedButton != core.MouseButtonLeft {
				dragging = false
				return
			}
			dx := float32(float64(ev.Position.X) - lastX)
			dy := float32(float64(ev.Position.Y) - lastY)
			lastX, lastY = float64(ev.Position.X), float64(ev.Position.Y)
			if dx != 0 || dy != 0 {
				l.OrbitKilnDrag(dx, dy)
				orbitRev.Set(orbitRev.Get() + 1)
			}
		},
		OnMouseUp: func(ev core.MouseButtonEvent) {
			dragging = false
		},
		OnWheel: func(ev core.WheelEvent) bool {
			if ev.Delta.Y != 0 {
				l.ZoomKiln(float32(ev.Delta.Y))
				orbitRev.Set(orbitRev.Get() + 1)
			}
			return true
		},
		Children: []core.Node{
			overlayCanvas,
			// HUD badges (dynamic on rev and local orbitRev)
			core.Dynamic(func(cx *core.Scope) core.Node {
				_ = rev.Get()
				_ = orbitRev.Get()
				applyPalette(cx.Env().Dark())
				ks := l.Kiln()
				s3d := l.KilnScene3D()
				hudKids := []core.Node{}
				showOverlayBadge := ks.OverlayText != "" && (l.IsSeeded() || ks.Camera == "orbit" || ks.IsolateKey != "" || ks.Shading == "wire" || ks.Skeleton)
				if showOverlayBadge {
					hudKids = append(hudKids, core.View{
						Style: core.Style{
							Position:     core.Absolute,
							Top:          core.Pt(10),
							Left:         core.Pt(10),
							Padding:      core.Symmetric(4, 9),
							CornerRadius: 5,
							Background:   core.RGBA(0x0B0D12, 0.78),
						},
						Children: []core.Node{
							core.Text{TestID: "kiln-overlay-badge", Content: ks.OverlayText, Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: colWhite}},
						},
					})
				}
				if ks.Loading {
					loadText := l.tr("正在加载 3D 场景...", "Loading 3D scene...")
					if ks.LoadingLabel != "" {
						loadText = l.tr("正在加载 ", "Loading ") + ks.LoadingLabel + "..."
					}
					hudKids = append(hudKids, core.View{
						Style: core.Style{
							Position:       core.Absolute,
							Top:            core.Pt(0),
							Left:           core.Pt(0),
							Right:          core.Pt(0),
							Bottom:         core.Pt(0),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Background:     core.RGBA(0x0B0F18, 0.52),
						},
						Children: []core.Node{
							core.View{
								TestID: "kiln-loading-badge",
								Style: core.Style{
									Padding:      core.Symmetric(8, 16),
									CornerRadius: 8,
									Background:   core.RGBA(0x0F172A, 0.92),
									BorderWidth:  1,
									BorderColor:  core.RGBA(0x94A3B8, 0.25),
								},
								Children: []core.Node{
									core.Text{Content: loadText, Style: core.Style{FontSize: 13, FontWeight: 500, Color: colWhite}},
								},
							},
						},
					})
				}
				if s3d != nil && s3d.triCount > 0 {
					meta := fmt.Sprintf("%s · %d tris", l.tr("拖拽旋转 · 滚轮缩放", "Drag to orbit · Scroll to zoom"), s3d.triCount)
					hudKids = append(hudKids, core.View{
						Style: core.Style{
							Position:     core.Absolute,
							Bottom:       core.Pt(10),
							Right:        core.Pt(10),
							Padding:      core.Symmetric(4, 9),
							CornerRadius: 5,
							Background:   core.RGBA(0x0B0D12, 0.72),
						},
						Children: []core.Node{
							core.Text{Content: meta, Style: core.Style{FontFamily: monoFont, FontSize: 11, Color: core.RGBA(0xE2E8F0, 0.90)}},
						},
					})
				}
				if ks.IsolateKey != "" {
					hudKids = append(hudKids, core.View{
						Style: core.Style{Position: core.Absolute, Top: core.Pt(10), Right: core.Pt(10)},
						Children: []core.Node{
							secondaryBtn("kiln-exit-isolate", l.tr("退出隔离", "Exit Isolate"), nil, 28, func() {
								l.ExitKilnIsolate()
							}),
						},
					})
				}
				if ks.Camera == "orbit" && ks.IsolateKey == "" {
					hudKids = append(hudKids, core.View{
						Style: core.Style{
							Position:     core.Absolute,
							Bottom:       core.Pt(10),
							Left:         core.Pt(10),
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          8,
							Padding:      core.Symmetric(4, 10),
							CornerRadius: 6,
							Background:   core.RGBA(0x0B0D12, 0.82),
						},
						Children: []core.Node{
							secondaryBtn("kiln-orbit-left", "−30°", nil, 24, func() { l.StepKilnOrbit(-30) }),
							core.Text{Content: fmt.Sprintf("%s %d°", l.tr("环绕视角", "Orbit"), ks.Azimuth), Style: core.Style{FontSize: 12, Color: colWhite}},
							secondaryBtn("kiln-orbit-right", "+30°", nil, 24, func() { l.StepKilnOrbit(30) }),
						},
					})
				}
				return core.View{
					Style:    core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0)},
					Children: hudKids,
				}
			}),
		},
	}

	return gpu.View(cx, gpu.ViewProps{
		TestID:      "kiln-gpu-viewport",
		Label:       "Kiln 3D Viewport",
		DepthFormat: kilnViewportDepthFormat,
		Style: core.Style{
			Width:  core.Pct(100),
			Height: core.Pt(424),
		},
		Children: []core.Node{interactiveOverlay},
		OnReady: func(dev *gpu.Device) {
			drop()
			gr, err := newKilnGPURenderer(dev)
			if err != nil {
				gpuActive.Set(false)
				return
			}
			r = gr
			gpuActive.Set(true)
		},
		OnFrame: func(f *gpu.Frame) {
			if r == nil {
				return
			}
			r.renderFrame(f, l.kilnViewportSnap())
		},
		OnDeviceLost: func(gpu.DeviceLostEvent) { drop() },
		OnError: func(err gpu.Error) {
			if err.Code == gpu.ErrUnsupported {
				drop()
			}
		},
	})
}
