package thumbcache

import (
	"bufio"
	"bytes"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	thumbDepthFormat        = gpu.FormatDepth32Float
	virtualMaterialPreview  = "__thumbcache_material__.material.yaml"
	defaultOrbitYaw         = float32(0.6)
	defaultOrbitPitch       = float32(0.42)
	defaultMaterialOrbitYaw = float32(0.55)
	defaultMaterialPitch    = float32(0.35)
)

func noSky(*gpu.RenderPass) {}

// DefaultLights returns the studio light rig used for 3D model, material, and prefab thumbnails.
func DefaultLights() render3d.LightRig {
	return render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.34, Y: 0.38, Z: 0.44}, Intensity: 1},
		Directional: []render3d.DirectionalLight{
			{
				Direction: math3d.Vec3{X: -0.45, Y: -0.8, Z: -0.4},
				Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.88},
				Intensity: 3,
			},
			{
				Direction: math3d.Vec3{X: 0.65, Y: 0.3, Z: 0.55},
				Color:     math3d.Vec3{X: 0.45, Y: 0.55, Z: 0.72},
				Intensity: 0.9,
			},
		},
	}
}

// OrbitCamera creates a perspective camera orbiting target at (yaw, pitch, dist) with clip planes.
func OrbitCamera(target [3]float32, yaw, pitch, dist, near, far, aspect float32) *scene3d.Camera {
	if aspect <= 0 {
		aspect = 1
	}
	if dist <= 1e-4 {
		dist = 2
	}
	if near <= 0 {
		near = max(dist*1e-3, 1e-3)
	}
	if far <= near {
		far = near + dist*4
	}
	cp := float32(math.Cos(float64(pitch)))
	sp := float32(math.Sin(float64(pitch)))
	sy := float32(math.Sin(float64(yaw)))
	cy := float32(math.Cos(float64(yaw)))

	pos := math3d.Vec3{
		X: target[0] + dist*cp*sy,
		Y: target[1] + dist*sp,
		Z: target[2] + dist*cp*cy,
	}
	// Camera-local up so straight-down or straight-up views stay well-defined.
	up := math3d.Vec3{
		X: -sp * sy,
		Y: cp,
		Z: -sp * cy,
	}
	cam := scene3d.NewPerspectiveCamera(pos, float32(math.Pi/4), aspect, near, far)
	cam.LookAt(math3d.Vec3{X: target[0], Y: target[1], Z: target[2]}, up)
	return cam
}

func frameBoundsCamera(bounds math3d.AABB, yaw, pitch float32, size int) *scene3d.Camera {
	c := bounds.Center()
	ext := bounds.Size()
	radius := math.Max(0.5*math.Sqrt(float64(ext.X*ext.X+ext.Y*ext.Y+ext.Z*ext.Z)), 1e-3)
	fov := math.Pi / 4
	dist := radius / math.Sin(fov/2) * 1.08
	near := math.Max(dist-radius*1.6, dist*1e-3)
	far := dist + radius*1.6
	_ = size
	return OrbitCamera([3]float32{c.X, c.Y, c.Z}, yaw, pitch, float32(dist), float32(near), float32(far), 1)
}

type confinedAssets struct {
	rootDir string
	files   *scenemodel.Assets
}

func (a confinedAssets) Model(p string) (*gltf.Document, error) {
	if a.files == nil {
		return nil, fmt.Errorf("thumbcache: no project directory for model %q", p)
	}
	return a.files.Model(p)
}

func (a confinedAssets) Material(p string) (*resource.Material, error) {
	if a.files == nil {
		return nil, fmt.Errorf("thumbcache: no project directory for material %q", p)
	}
	return a.files.Material(p)
}

func (a confinedAssets) Image(p string) (image.Image, error) {
	if a.rootDir == "" {
		return nil, fmt.Errorf("thumbcache: no project directory for image %q", p)
	}
	raw, err := readConfinedFileLimited(a.rootDir, p, maxImageFileBytes)
	if err != nil {
		return nil, err
	}
	return decodeBoundedImage(p, raw)
}

func (a confinedAssets) KTX2(p string) ([]byte, error) {
	if a.files == nil {
		return nil, fmt.Errorf("thumbcache: no project directory for ktx2 %q", p)
	}
	return a.files.KTX2(p)
}

func (a confinedAssets) Shader(p string) ([]byte, error) {
	if a.files == nil {
		return nil, fmt.Errorf("thumbcache: no project directory for shader %q", p)
	}
	return a.files.Shader(p)
}

type materialOverrideAssets struct {
	mat  resource.Material
	base confinedAssets
}

func (a materialOverrideAssets) Model(p string) (*gltf.Document, error) { return a.base.Model(p) }
func (a materialOverrideAssets) Material(p string) (*resource.Material, error) {
	if p == virtualMaterialPreview {
		cp := a.mat
		return &cp, nil
	}
	return a.base.Material(p)
}
func (a materialOverrideAssets) Image(p string) (image.Image, error) { return a.base.Image(p) }
func (a materialOverrideAssets) KTX2(p string) ([]byte, error)       { return a.base.KTX2(p) }
func (a materialOverrideAssets) Shader(p string) ([]byte, error)     { return a.base.Shader(p) }

func buildAssetsForRoot(rootDir string) confinedAssets {
	if rootDir == "" {
		return confinedAssets{}
	}
	return confinedAssets{
		rootDir: rootDir,
		files:   scenemodel.NewAssets(newConfinedDirFS(rootDir)),
	}
}

func drawBuiltWithSoftwareRenderer(sr *gpu.SoftwareRenderer, built *scenemodel.Built, cam *scene3d.Camera, lights render3d.LightRig, unlit bool) (*image.RGBA, error) {
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "thumbcache.3d",
		DepthFormat: thumbDepthFormat,
	})
	if err != nil {
		return nil, fmt.Errorf("thumbcache: 3D renderer: %w", err)
	}
	defer func() { _ = r.Close() }()
	if unlit {
		if err := r.SetShading(scenemodel.ShadingUnlit); err != nil {
			return nil, fmt.Errorf("thumbcache: set unlit: %w", err)
		}
	}
	if _, err := r.Prepare(cam, lights); err != nil {
		return nil, fmt.Errorf("thumbcache: prepare 3D: %w", err)
	}
	enc := dev.BeginEncoder()
	if err := r.RecordTransmissionBackground(enc, core.Color(0), noSky); err != nil {
		return nil, fmt.Errorf("thumbcache: transmission background: %w", err)
	}
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "thumbcache.3d",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.Color(0)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		return nil, fmt.Errorf("thumbcache: software GPU: %w", err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out, nil
}

func computeBuiltBounds(built *scenemodel.Built) math3d.AABB {
	bounds := math3d.AABBEmpty()
	if built == nil {
		return bounds
	}
	for _, d := range built.Drawables {
		bounds = bounds.Union(d.Node.LocalBounds.Transform(d.Node.WorldMatrix()))
	}
	return bounds
}

func renderModelThumbnail(sr *gpu.SoftwareRenderer, size int, rootDir, rel, mesh string, yaw, pitch float32) (*image.RGBA, error) {
	obj := sceneformat.ObjectDoc{ID: "model", Mesh: mesh, Model: rel}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "model", Objects: []sceneformat.ObjectDoc{obj}}},
	}
	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), buildAssetsForRoot(rootDir))
	if err != nil {
		return nil, err
	}
	bounds := computeBuiltBounds(built)
	if bounds.Empty() {
		return nil, fmt.Errorf("thumbcache: model %q draws no geometry", rel+mesh)
	}
	cam := frameBoundsCamera(bounds, yaw, pitch, size)
	return drawBuiltWithSoftwareRenderer(sr, built, cam, DefaultLights(), false)
}

func renderMaterialThumbnail(sr *gpu.SoftwareRenderer, size int, rootDir string, data []byte, yaw, pitch float32) (*image.RGBA, error) {
	mat, err := resource.ParseAs[*resource.Material](data)
	if err != nil {
		return nil, fmt.Errorf("thumbcache: parse material: %w", err)
	}
	return RenderMaterialBallWithSR(sr, size, rootDir, *mat, yaw, pitch)
}

// RenderMaterialBallWithSR renders a PBR shader-ball preview for mat onto an existing SoftwareRenderer.
func RenderMaterialBallWithSR(sr *gpu.SoftwareRenderer, size int, rootDir string, mat resource.Material, yaw, pitch float32) (*image.RGBA, error) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "preview",
			Objects: []sceneformat.ObjectDoc{{
				ID:       "ball",
				Mesh:     sceneformat.MeshSphere,
				Material: virtualMaterialPreview,
			}},
		}},
	}
	world := scene3d.NewScene()
	assets := materialOverrideAssets{mat: mat, base: buildAssetsForRoot(rootDir)}
	built, err := scenemodel.Build(doc, world.Root(), assets)
	if err != nil {
		return nil, fmt.Errorf("thumbcache: build material ball: %w", err)
	}
	cam := OrbitCamera([3]float32{0, 0, 0}, yaw, pitch, 1.95, 0.1, 20, 1)
	_ = size
	return drawBuiltWithSoftwareRenderer(sr, built, cam, DefaultLights(), mat.Unlit)
}

// parseTopLevelPrefabFields validates basic top-level YAML mapping structure and extracts
// top-level string fields for prefab thumbnail dispatch.
func parseTopLevelPrefabFields(data []byte) (fields map[string]string, hasLayers bool, err error) {
	fields = make(map[string]string)
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), int(maxYAMLFileBytes)+1)
	validTop := 0
	for sc.Scan() {
		raw := sc.Text()
		if idx := strings.IndexByte(raw, '#'); idx >= 0 {
			raw = raw[:idx]
		}
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || trimmed == "---" || trimmed == "..." {
			continue
		}
		// Indented lines belong to nested blocks.
		if raw[0] == ' ' || raw[0] == '\t' || strings.HasPrefix(trimmed, "-") {
			continue
		}
		colon := strings.IndexByte(trimmed, ':')
		if colon <= 0 {
			return nil, false, fmt.Errorf("invalid prefab YAML line %q", trimmed)
		}
		key := strings.TrimSpace(trimmed[:colon])
		if key == "" || strings.ContainsAny(key, ":{}[]") {
			return nil, false, fmt.Errorf("invalid prefab YAML key %q", key)
		}
		validTop++
		val := strings.TrimSpace(trimmed[colon+1:])
		if strings.EqualFold(key, "layers") {
			hasLayers = true
		}
		val = strings.Trim(val, `"'`)
		fields[strings.ToLower(key)] = val
	}
	if validTop == 0 {
		return nil, false, fmt.Errorf("empty prefab YAML")
	}
	return fields, hasLayers, nil
}

// renderPrefabThumbnail renders a preview for a *.prefab.yaml file:
// - If scene-shaped or referencing a 3D model/mesh/material, renders the actual 3D geometry.
// - If referencing a particle emitter, renders the particle snapshot.
// - Otherwise renders a crisp shaded prefab cube emblem so valid prefabs never show an empty checkerboard.
func renderPrefabThumbnail(sr *gpu.SoftwareRenderer, size int, rootDir, rel string, data []byte) (*image.RGBA, bool, error) {
	fields, hasLayers, err := parseTopLevelPrefabFields(data)
	if err != nil {
		return nil, false, fmt.Errorf("thumbcache: parse prefab %q: %w", rel, err)
	}

	// 1) Scene-shaped prefab (contains layers:): attempt to build with scenemodel.
	if hasLayers {
		if scDoc, err := sceneformat.Parse(data); err == nil && scDoc != nil {
			world := scene3d.NewScene()
			if built, berr := scenemodel.Build(scDoc, world.Root(), buildAssetsForRoot(rootDir)); berr == nil {
				if bounds := computeBuiltBounds(built); !bounds.Empty() {
					cam := frameBoundsCamera(bounds, defaultOrbitYaw, defaultOrbitPitch, size)
					img, rerr := drawBuiltWithSoftwareRenderer(sr, built, cam, DefaultLights(), false)
					if rerr == nil {
						return img, true, nil
					}
				}
			}
		}
	}

	// 2) Object-shaped prefab referencing model, mesh, material, or particles.
	modelPath := fields["model"]
	meshName := fields["mesh"]
	matPath := fields["material"]
	particlesPath := fields["particles"]

	if modelPath != "" || meshName != "" {
		if modelPath != "" {
			if clean, err := NormalizePath(modelPath); err == nil {
				modelPath = clean
			} else {
				modelPath = ""
			}
		}
		if matPath != "" {
			if clean, err := NormalizePath(matPath); err == nil {
				matPath = clean
			} else {
				matPath = ""
			}
		}
		if modelPath != "" || meshName != "" {
			obj := sceneformat.ObjectDoc{
				ID:       "prefab",
				Mesh:     meshName,
				Model:    modelPath,
				Material: matPath,
			}
			doc := &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers:  []sceneformat.LayerDoc{{Name: "prefab", Objects: []sceneformat.ObjectDoc{obj}}},
			}
			world := scene3d.NewScene()
			if built, err := scenemodel.Build(doc, world.Root(), buildAssetsForRoot(rootDir)); err == nil {
				if bounds := computeBuiltBounds(built); !bounds.Empty() {
					cam := frameBoundsCamera(bounds, defaultOrbitYaw, defaultOrbitPitch, size)
					if img, rerr := drawBuiltWithSoftwareRenderer(sr, built, cam, DefaultLights(), false); rerr == nil {
						return img, true, nil
					}
				}
			}
		}
	}

	if matPath != "" {
		if matBytes, err := readConfinedFileLimited(rootDir, matPath, maxYAMLFileBytes); err == nil {
			if img, rerr := renderMaterialThumbnail(sr, size, rootDir, matBytes, defaultMaterialOrbitYaw, defaultMaterialPitch); rerr == nil {
				return img, true, nil
			}
		}
	}

	if particlesPath != "" {
		if pBytes, err := readConfinedFileLimited(rootDir, particlesPath, maxYAMLFileBytes); err == nil {
			lower := strings.ToLower(particlesPath)
			if strings.HasSuffix(lower, ".particles3d.yaml") || strings.HasSuffix(lower, ".particles3d.yml") {
				if cfg3d, uerr := particles.UnmarshalConfig3DYAML(pBytes); uerr == nil {
					return RenderParticles3DAt(cfg3d, MidLifetime3D(cfg3d), defaultOrbitYaw, defaultOrbitPitch, size), false, nil
				}
			} else if cfg2d, uerr := particles.UnmarshalConfigYAML(pBytes); uerr == nil {
				return RenderParticles2DAt(cfg2d, MidLifetime2D(cfg2d), size), false, nil
			}
		}
	}

	// 3) Fallback: render a clean isometric prefab cube emblem in CPU RGBA (no GPU cost).
	return renderPrefabEmblem(size), false, nil
}

// renderPrefabEmblem draws a crisp shaded isometric blueprint cube for pure-data prefabs.
func renderPrefabEmblem(size int) *image.RGBA {
	if size <= 0 {
		size = DefaultSize
	}
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	cx := float64(size) * 0.5
	cy := float64(size) * 0.5
	r := float64(size) * 0.34

	// Isometric hexagon vertices for a cube:
	// top=(0,-r), topRight=(0.866r,-0.5r), botRight=(0.866r,0.5r),
	// bot=(0,r), botLeft=(-0.866r,0.5r), topLeft=(-0.866r,-0.5r), center=(0,0).
	const cos30 = 0.8660254
	top := [2]float64{cx, cy - r}
	tr := [2]float64{cx + r*cos30, cy - r*0.5}
	br := [2]float64{cx + r*cos30, cy + r*0.5}
	bot := [2]float64{cx, cy + r}
	bl := [2]float64{cx - r*cos30, cy + r*0.5}
	tl := [2]float64{cx - r*cos30, cy - r*0.5}
	mid := [2]float64{cx, cy}

	fillQuad(img, top, tr, mid, tl, color.RGBA{R: 0x6E, G: 0xA8, B: 0xFE, A: 0xFF})
	fillQuad(img, tl, mid, bot, bl, color.RGBA{R: 0x3D, G: 0x76, B: 0xD6, A: 0xFF})
	fillQuad(img, mid, tr, br, bot, color.RGBA{R: 0x26, G: 0x52, B: 0xA8, A: 0xFF})

	edge := color.RGBA{R: 0xC8, G: 0xDF, B: 0xFF, A: 0xFF}
	drawLineRGBA(img, top, tr, edge)
	drawLineRGBA(img, tr, br, edge)
	drawLineRGBA(img, br, bot, edge)
	drawLineRGBA(img, bot, bl, edge)
	drawLineRGBA(img, bl, tl, edge)
	drawLineRGBA(img, tl, top, edge)
	drawLineRGBA(img, tl, mid, edge)
	drawLineRGBA(img, tr, mid, edge)
	drawLineRGBA(img, mid, bot, edge)
	return img
}

func fillQuad(img *image.RGBA, a, b, c, d [2]float64, col color.RGBA) {
	fillTri(img, a, b, c, col)
	fillTri(img, a, c, d, col)
}

func fillTri(img *image.RGBA, a, b, c [2]float64, col color.RGBA) {
	bounds := img.Bounds()
	minX := max(bounds.Min.X, int(math.Floor(min(a[0], min(b[0], c[0])))))
	maxX := min(bounds.Max.X-1, int(math.Ceil(max(a[0], max(b[0], c[0])))))
	minY := max(bounds.Min.Y, int(math.Floor(min(a[1], min(b[1], c[1])))))
	maxY := min(bounds.Max.Y-1, int(math.Ceil(max(a[1], max(b[1], c[1])))))

	edgeFn := func(p0, p1 [2]float64, x, y float64) float64 {
		return (x-p0[0])*(p1[1]-p0[1]) - (y-p0[1])*(p1[0]-p0[0])
	}
	area := edgeFn(a, b, c[0], c[1])
	if math.Abs(area) < 1e-6 {
		return
	}
	sign := 1.0
	if area < 0 {
		sign = -1.0
	}
	for y := minY; y <= maxY; y++ {
		py := float64(y) + 0.5
		for x := minX; x <= maxX; x++ {
			px := float64(x) + 0.5
			if edgeFn(a, b, px, py)*sign >= 0 &&
				edgeFn(b, c, px, py)*sign >= 0 &&
				edgeFn(c, a, px, py)*sign >= 0 {
				img.SetRGBA(x, y, col)
			}
		}
	}
}

func drawLineRGBA(img *image.RGBA, a, b [2]float64, col color.RGBA) {
	dx := b[0] - a[0]
	dy := b[1] - a[1]
	steps := int(math.Ceil(math.Hypot(dx, dy) * 2))
	if steps < 1 {
		steps = 1
	}
	bounds := img.Bounds()
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		x := int(math.Round(a[0] + dx*t))
		y := int(math.Round(a[1] + dy*t))
		if x >= bounds.Min.X && x < bounds.Max.X && y >= bounds.Min.Y && y < bounds.Max.Y {
			img.SetRGBA(x, y, col)
		}
	}
}
