package launcher

import (
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"

	"github.com/nsgo-dev/game/pkg/ktx2"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const kilnViewportDepthFormat = gpu.FormatDepth24Plus

// kilnScene3D holds the real compiled `scenemodel.Built` 3D scene loaded from a `.scene.yaml`
// file on disk, along with a matte-clay clone for Clay shading and default camera framing.
type kilnScene3D struct {
	gen       uint64
	scenePath string
	world     *scene3d.Scene
	built     *scenemodel.Built
	clayWorld *scene3d.Scene
	clayBuilt *scenemodel.Built

	hasSceneCam  bool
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

// extractKilnMaterialsFromBuilt extracts real PBR materials (such as those embedded inside a
// glTF `.glb` model) for display in the Kiln Materials inspector panel.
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

// decodeKilnKTX2Textures decodes embedded KTX2 textures to RGBA8 images so GPU upload uses
// uncompressed RGBA8 identically to scenemodel.RenderImage across all GPU backends.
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

// resolveKilnAssetRoot finds the filesystem root against which `model:` and `material:` paths
// in scenePath resolve (either scenePath's directory or its parent project directory).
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

// loadKilnScene3D parses and builds a real 3D scene from a `.scene.yaml` file on disk using
// `sceneformat.LoadFile` and `scenemodel.Build`. Returns nil (without error) when the scene
// has no 3D drawables (e.g. a 2D-only scene), so the caller can fall back cleanly.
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
	// Decode KTX2 textures to RGBA8 on CPU so every GPU backend (including Metal BC7/ASTC paths)
	// displays glTF embedded KTX2 textures with the exact same fidelity as scenemodel.RenderImage.
	decodeKilnKTX2Textures(built)

	// Build a second matte-clay instance for true Blender-style Clay shading with real shadows.
	clayWorld := scene3d.NewScene()
	clayBuilt, clayErr := scenemodel.Build(doc, clayWorld.Root(), assets)
	if clayErr == nil && clayBuilt != nil {
		clayColor := math3d.Vec4{X: 0.72, Y: 0.74, Z: 0.78, W: 1}
		for _, d := range clayBuilt.Drawables {
			for i := range d.Parts {
				m := &d.Parts[i].Material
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
				d.Parts[i].VertexColors = nil
			}
		}
	}

	world.UpdateTransforms()
	if clayWorld != nil {
		clayWorld.UpdateTransforms()
	}

	s3d := &kilnScene3D{
		gen:        gen,
		scenePath:  absPath,
		world:      world,
		built:      built,
		clayWorld:  clayWorld,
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

	// If the scene authors an active 3D camera, derive initial yaw/pitch/distance from it so
	// Scene Cam matches the rendered thumbnail pixel-for-pixel and Orbit drags smoothly from it.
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

// kilnBuiltWorldBounds computes the world-space AABB of all drawables (or only those belonging
// to objectID and its descendants when objectID is non-empty).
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
	// If isolateID matches at least one drawable, hide all non-matching drawables;
	// otherwise (e.g. a light or camera node selected) keep the scene visible.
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

// applyKilnFramePose applies subtle 3D animation for timeline frames (1..24) on known dynamic nodes
// (pelican wheels, shrine core, drone thrusters) so pressing Play brings the 3D scene to life.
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

// kilnCameraFor builds the active `scene3d.Camera` for the current viewport size and Kiln state.
func (s3d *kilnScene3D) cameraFor(ks KilnState, w, h float32) *scene3d.Camera {
	aspect := float32(16.0 / 9.0)
	if w > 0 && h > 0 {
		aspect = w / h
	}
	// When using Scene Cam with no isolate, no custom drag, and frame 1, prefer the authored
	// camera directly so the viewport matches the rendered thumbnail pixel-for-pixel.
	if ks.Camera == "scene" && ks.IsolateKey == "" && !ks.OrbitCustom && ks.Frame <= 1 && s3d.built != nil {
		if camObj, ok := s3d.built.ActiveCameraObject(); ok && camObj != nil {
			return camObj.SceneCamera(aspect)
		}
	}

	target := s3d.defaultTarget
	dist := s3d.defaultDist
	yaw := s3d.defaultYaw
	pitch := s3d.defaultPitch

	if ks.OrbitCustom {
		yaw = ks.OrbitYaw
		pitch = ks.OrbitPitch
		if ks.OrbitDist > 0 {
			dist = ks.OrbitDist
		}
	} else if ks.Camera == "orbit" {
		yaw = s3d.defaultYaw + float32(ks.Azimuth)*math.Pi/180.0
	} else if ks.Frame > 1 && ks.ExampleID != "pelican" {
		// Gentle 360-degree turntable playback on timeline scrub/play.
		yaw = s3d.defaultYaw + float32(ks.Frame-1)/24.0*2.0*math.Pi
	}

	// Auto-frame onto the isolated object when isolation is active.
	if ks.IsolateKey != "" && ks.IsolateKey != "scene" {
		if minB, maxB, ok := kilnBuiltWorldBounds(s3d.built, ks.IsolateKey); ok {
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
			if !ks.OrbitCustom {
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

type kilnGPURenderer struct {
	dev      *gpu.Device
	sky      *render3d.SkyboxPipeline
	skyCube  *render3d.GPUCubemap
	skyGroup *gpu.BindGroup

	litScene  *scenemodel.Renderer
	clayScene *scenemodel.Renderer
	gen       uint64

	lastKey  kilnGPUFrameKey
	hasDrawn bool
}

func newKilnGPURenderer(dev *gpu.Device) (*kilnGPURenderer, error) {
	r := &kilnGPURenderer{dev: dev}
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
	if r.litScene != nil {
		_ = r.litScene.Close()
		r.litScene = nil
	}
	if r.clayScene != nil {
		_ = r.clayScene.Close()
		r.clayScene = nil
	}
	r.hasDrawn = false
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

func (r *kilnGPURenderer) renderFrame(f *gpu.Frame, s3d *kilnScene3D, ks KilnState) {
	if r == nil || f == nil {
		return
	}
	w, h := f.Size()
	if w <= 0 || h <= 0 {
		return
	}
	var gen uint64
	if s3d != nil {
		gen = s3d.gen
	}
	key := kilnGPUFrameKey{
		gen:       gen,
		shading:   ks.Shading,
		camera:    ks.Camera,
		azimuth:   ks.Azimuth,
		orbitCust: ks.OrbitCustom,
		yawQ:      int32(math.Round(float64(ks.OrbitYaw) * 1000)),
		pitchQ:    int32(math.Round(float64(ks.OrbitPitch) * 1000)),
		distQ:     int32(math.Round(float64(ks.OrbitDist) * 1000)),
		isolate:   ks.IsolateKey,
		frame:     ks.Frame,
		w:         w,
		h:         h,
	}
	if r.hasDrawn && key == r.lastKey {
		return
	}

	// Wireframe mode is drawn crisply on the transparent DebugDraw canvas overlay;
	// clear the GPU surface to dark viewport tone.
	if s3d == nil || s3d.built == nil || ks.Shading == "wire" {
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

	if r.gen != s3d.gen {
		r.closeScenes()
		r.gen = s3d.gen
	}

	useClay := ks.Shading == "clay" && s3d.clayBuilt != nil
	activeBuilt := s3d.built
	activeWorld := s3d.world
	if useClay {
		activeBuilt = s3d.clayBuilt
		activeWorld = s3d.clayWorld
	}

	applyKilnIsolation(activeBuilt, ks.IsolateKey)
	applyKilnFramePose(s3d, activeBuilt, ks.Frame)
	if activeWorld != nil {
		activeWorld.UpdateTransforms()
	}

	var activeRenderer *scenemodel.Renderer
	if useClay {
		if r.clayScene == nil {
			sr, err := scenemodel.NewRenderer(nil, r.dev, s3d.clayBuilt, scenemodel.RendererOptions{
				Label:       "launcher.kiln.clay",
				DepthFormat: kilnViewportDepthFormat,
			})
			if err != nil {
				return
			}
			r.clayScene = sr
		}
		activeRenderer = r.clayScene
	} else {
		if r.litScene == nil {
			sr, err := scenemodel.NewRenderer(nil, r.dev, s3d.built, scenemodel.RendererOptions{
				Label:       "launcher.kiln.lit",
				DepthFormat: kilnViewportDepthFormat,
			})
			if err != nil {
				return
			}
			r.litScene = sr
		}
		activeRenderer = r.litScene
	}

	shading := scenemodel.ShadingLit
	if ks.Shading == "normal" {
		shading = scenemodel.ShadingNormal
	}
	if err := activeRenderer.SetShading(shading); err != nil {
		return
	}
	activeRenderer.SetViewport(float32(w), float32(h))

	cam := s3d.cameraFor(ks, float32(w), float32(h))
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
	if ks.Shading == "normal" {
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
	if ks.Shading != "normal" {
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

// kilnGPUViewport mounts a persistent hardware-accelerated 3D `gpu.View` with interactive
// mouse-drag orbit, wheel zoom, and a transparent `render3d.DebugDraw` overlay for wireframe,
// perspective grid, world axes, and selected-object bounding boxes.
func kilnGPUViewport(cx *core.Scope, rev *core.Signal[uint64], l *Launcher) core.Node {
	var r *kilnGPURenderer
	gpuActive := core.NewSignal(cx, false)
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
			Height: core.Pt(420),
		},
		Draw: func(d *core.Drawing, s core.Size) {
			ks := l.Kiln()
			s3d := l.KilnScene3D()
			w, h := float32(s.Width), float32(s.Height)
			if w <= 1 || h <= 1 {
				return
			}

			// Fallback when scene has no 3D geometry (2D-only scene) or seeded prototype mode.
			if s3d == nil || s3d.built == nil {
				if l.IsSeeded() {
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
					if dr == nil || dr.Node == nil || !dr.Node.Visible {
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
			Height: core.Pt(420),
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
			}
		},
		OnMouseUp: func(ev core.MouseButtonEvent) {
			dragging = false
		},
		OnWheel: func(ev core.WheelEvent) {
			if ev.Delta.Y != 0 {
				l.ZoomKiln(float32(ev.Delta.Y))
			}
		},
		Children: []core.Node{
			overlayCanvas,
			// HUD badges (dynamic on rev)
			core.Dynamic(func(cx *core.Scope) core.Node {
				_ = rev.Get()
				applyPalette(cx.Env().Dark())
				ks := l.Kiln()
				s3d := l.KilnScene3D()
				hudKids := []core.Node{
					core.View{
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
					},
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
			Height: core.Pt(420),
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
			ks := l.Kiln()
			s3d := l.KilnScene3D()
			r.renderFrame(f, s3d, ks)
		},
		OnDeviceLost: func(gpu.DeviceLostEvent) { drop() },
		OnError: func(err gpu.Error) {
			if err.Code == gpu.ErrUnsupported {
				drop()
			}
		},
	})
}
