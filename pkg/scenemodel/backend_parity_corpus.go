package scenemodel

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"math"
	"path"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// BackendParityWidth is the default width in pixels for the cross-GPU
	// backend 3D visual parity corpus.
	BackendParityWidth = 128
	// BackendParityHeight is the default height in pixels for the cross-GPU
	// backend 3D visual parity corpus.
	BackendParityHeight = 96
)

// BackendParityScene describes one deterministic, self-contained procedural 3D
// scene in the cross-GPU backend visual parity corpus.
type BackendParityScene struct {
	// Name is the stable scene identifier used in subtests and diff artifact filenames.
	Name string
	// Category summarizes the 3D rendering features exercised by the scene.
	Category string
	// Built holds the constructed scene graph, drawables, lights, and environment.
	Built *Built
	// Camera is the scene's active camera configured for the requested aspect ratio.
	Camera *scene3d.Camera
	// ClearColor is the fallback clear color used when the scene does not draw a sky.
	ClearColor core.Color
	// UseHDRPost renders the scene through PostTarget (HDR + Bloom + ToneMap)
	// followed by a GPU render3d.FXAAPass in PostTarget.Composer().
	UseHDRPost bool
	// ShadowResolution overrides the directional/CSM shadow map resolution when non-zero.
	ShadowResolution uint32
}

// BackendParityCorpus builds the deterministic 7-scene 3D visual parity corpus
// without any external asset files, covering PBR metallic/roughness + normal
// maps, clearcoat/sheen/subsurface material lobes, IBL + CSM shadows, alpha
// cutout + refractive transmission, skinned + morph-target meshes, toon shading
// + screen-space outlines, and HDR bloom + tone mapping + FXAA post-processing.
func BackendParityCorpus(width, height int) ([]BackendParityScene, error) {
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("scenemodel: backend parity size %dx%d must be positive", width, height)
	}
	aspect := float32(width) / float32(height)
	builders := []func(float32) (BackendParityScene, error){
		buildParityPBRNormalScene,
		buildParityMaterialLobesScene,
		buildParityIBLCSMSshadowsScene,
		buildParityCutoutTransmissionScene,
		buildParitySkinnedMorphScene,
		buildParityToonOutlineScene,
		buildParityHDRBloomFXAAScene,
	}
	scenes := make([]BackendParityScene, 0, len(builders))
	for _, fn := range builders {
		s, err := fn(aspect)
		if err != nil {
			return nil, err
		}
		scenes = append(scenes, s)
	}
	return scenes, nil
}

// RecordBackendParityScene prepares and records scene into target (a *gpu.Encoder
// or *gpu.Frame) targeting dev's swapchain surface at width by height pixels.
// The returned cleanup function releases all GPU resources created for scene
// and must be called after the submitted commands complete on the GPU.
func RecordBackendParityScene(dev *gpu.Device, target render3d.ShadowPassTarget, scene BackendParityScene, width, height int) (cleanup func() error, err error) {
	if dev == nil {
		return nil, errors.New("scenemodel: nil gpu device")
	}
	if scene.Built == nil || scene.Camera == nil {
		return nil, fmt.Errorf("scenemodel: parity scene %q missing Built or Camera", scene.Name)
	}
	surfaceFmt := dev.SurfaceFormat()
	if surfaceFmt == gpu.FormatUndefined {
		surfaceFmt = gpu.FormatRGBA8Unorm
	}

	if scene.UseHDRPost {
		post, err := NewPostTarget(nil, dev, scene.Built, PostTargetOptions{
			Width:        width,
			Height:       height,
			TargetFormat: surfaceFmt,
			DepthFormat:  gpu.FormatDepth24Plus,
		})
		if err != nil {
			return nil, fmt.Errorf("scenemodel: parity %s NewPostTarget: %w", scene.Name, err)
		}
		fxaaPass, err := render3d.NewFXAAPass(nil, dev, render3d.FXAAPassDesc{
			Label:        "parity." + scene.Name + ".fxaa",
			TargetFormat: surfaceFmt,
			Options:      render3d.DefaultFXAAOptions(),
		})
		if err != nil {
			_ = post.Close()
			return nil, fmt.Errorf("scenemodel: parity %s NewFXAAPass: %w", scene.Name, err)
		}
		if err := post.Composer().AddPass(render3d.NewFXAAPostPass(fxaaPass)); err != nil {
			_ = fxaaPass.Close()
			_ = post.Close()
			return nil, fmt.Errorf("scenemodel: parity %s AddPass(FXAA): %w", scene.Name, err)
		}
		r, err := NewRenderer(nil, dev, scene.Built, RendererOptions{
			Label:            "parity." + scene.Name,
			ColorFormat:      post.ColorFormat(),
			DepthFormat:      post.DepthFormat(),
			LinearOutput:     true,
			ShadowResolution: scene.ShadowResolution,
		})
		if err != nil {
			_ = post.Close()
			return nil, fmt.Errorf("scenemodel: parity %s NewRenderer: %w", scene.Name, err)
		}
		r.SetViewport(float32(width), float32(height))
		if _, err := r.PrepareScene(scene.Camera); err != nil {
			_ = r.Close()
			_ = post.Close()
			return nil, fmt.Errorf("scenemodel: parity %s PrepareScene: %w", scene.Name, err)
		}
		r.RecordScene(target, post.RenderPassDesc(r.ClearColor(scene.ClearColor)))
		post.BeginFrame()
		if err := post.Execute(target, nil, nil, nil, 0.016); err != nil {
			_ = r.Close()
			_ = post.Close()
			return nil, fmt.Errorf("scenemodel: parity %s PostTarget.Execute: %w", scene.Name, err)
		}
		return func() error {
			return errors.Join(r.Close(), post.Close())
		}, nil
	}

	r, err := NewRenderer(nil, dev, scene.Built, RendererOptions{
		Label:            "parity." + scene.Name,
		ColorFormat:      surfaceFmt,
		DepthFormat:      gpu.FormatDepth24Plus,
		ShadowResolution: scene.ShadowResolution,
	})
	if err != nil {
		return nil, fmt.Errorf("scenemodel: parity %s NewRenderer: %w", scene.Name, err)
	}
	r.SetViewport(float32(width), float32(height))
	if _, err := r.PrepareScene(scene.Camera); err != nil {
		_ = r.Close()
		return nil, fmt.Errorf("scenemodel: parity %s PrepareScene: %w", scene.Name, err)
	}
	r.RecordScene(target, gpu.RenderPassDesc{
		Label: "parity." + scene.Name,
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: r.ClearColor(scene.ClearColor),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1,
		},
	})
	return r.Close, nil
}

// RenderBackendParitySoftware renders scene on NSGo's software GPU at width by
// height pixels and returns an independent RGBA copy as the deterministic
// reference frame.
func RenderBackendParitySoftware(scene BackendParityScene, width, height int) (*image.RGBA, error) {
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	defer sr.Close()

	dev := sr.Device()
	enc := dev.BeginEncoder()
	cleanup, err := RecordBackendParityScene(dev, enc, scene, width, height)
	if err != nil {
		return nil, err
	}
	defer func() { _ = cleanup() }()

	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		return nil, fmt.Errorf("scenemodel: software parity %s: %w", scene.Name, err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out, nil
}

func parityEncodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type parityMemFS map[string][]byte

func (m parityMemFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	data, ok := m[name]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return &parityMemFile{name: path.Base(name), r: bytes.NewReader(data), size: int64(len(data))}, nil
}

type parityMemFile struct {
	name string
	r    *bytes.Reader
	size int64
}

func (f *parityMemFile) Stat() (fs.FileInfo, error) {
	return parityMemInfo{name: f.name, size: f.size}, nil
}
func (f *parityMemFile) Read(p []byte) (int, error) { return f.r.Read(p) }
func (f *parityMemFile) Close() error               { return nil }

var _ io.Reader = (*parityMemFile)(nil)

type parityMemInfo struct {
	name string
	size int64
}

func (i parityMemInfo) Name() string       { return i.name }
func (i parityMemInfo) Size() int64        { return i.size }
func (i parityMemInfo) Mode() fs.FileMode  { return 0o444 }
func (i parityMemInfo) ModTime() time.Time { return time.Time{} }
func (i parityMemInfo) IsDir() bool        { return false }
func (i parityMemInfo) Sys() any           { return nil }

func buildParityYAMLScene(name, category, sceneYAML string, files parityMemFS, aspect float32, clearColor core.Color) (BackendParityScene, error) {
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		return BackendParityScene{}, fmt.Errorf("scenemodel: parity %s parse: %w", name, err)
	}
	var assets *Assets
	if len(files) > 0 {
		assets = NewAssets(files)
	}
	built, err := Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		return BackendParityScene{}, fmt.Errorf("scenemodel: parity %s build: %w", name, err)
	}
	cam, ok := built.ActiveCamera(aspect)
	if !ok || cam == nil {
		return BackendParityScene{}, fmt.Errorf("scenemodel: parity %s missing active camera", name)
	}
	return BackendParityScene{
		Name:       name,
		Category:   category,
		Built:      built,
		Camera:     cam,
		ClearColor: clearColor,
	}, nil
}

func buildParityPBRNormalScene(aspect float32) (BackendParityScene, error) {
	// Procedural wavy tangent-space normal map.
	const texSize = 32
	nImg := image.NewNRGBA(image.Rect(0, 0, texSize, texSize))
	cImg := image.NewNRGBA(image.Rect(0, 0, texSize, texSize))
	for y := range texSize {
		v := float64(y) / texSize * 2 * math.Pi
		for x := range texSize {
			u := float64(x) / texSize * 2 * math.Pi
			nx := 0.55 * math.Sin(u*3)
			ny := 0.55 * math.Cos(v*3)
			nz := math.Sqrt(max(0.05, 1-nx*nx-ny*ny))
			nImg.SetNRGBA(x, y, color.NRGBA{
				R: uint8(math.Round((nx*0.5 + 0.5) * 255)),
				G: uint8(math.Round((ny*0.5 + 0.5) * 255)),
				B: uint8(math.Round((nz*0.5 + 0.5) * 255)),
				A: 255,
			})
			checker := ((x / 8) + (y / 8)) % 2
			if checker == 0 {
				cImg.SetNRGBA(x, y, color.NRGBA{R: 215, G: 112, B: 74, A: 255})
			} else {
				cImg.SetNRGBA(x, y, color.NRGBA{R: 158, G: 76, B: 52, A: 255})
			}
		}
	}
	normalPNG, err := parityEncodePNG(nImg)
	if err != nil {
		return BackendParityScene{}, err
	}
	checkerPNG, err := parityEncodePNG(cImg)
	if err != nil {
		return BackendParityScene{}, err
	}

	const sceneYAML = `version: 4
name: ParityPBRNormal
environment:
  sky:
    kind: gradient
    zenith: "#355c9c"
    horizon: "#c8dcf0"
    ground: "#242830"
  iblIntensity: 0.75
  tonemapping: aces
layers:
  - name: world
    objects:
      - id: cam
        "y": 0.9
        posZ: 3.3
        rotX: -0.18
        camera:
          projection: perspective
          fov: 45
          current: true
      - id: key
        rotX: -0.7
        rotY: 0.55
        light:
          kind: directional
          color: "#fff2dd"
          intensity: 3.0
      - id: fill
        rotX: -0.35
        rotY: -1.1
        light:
          kind: directional
          color: "#8eb8ff"
          intensity: 1.2
      - id: gold_sphere
        x: -0.82
        "y": 0.52
        mesh: sphere
        material: materials/gold.material.yaml
      - id: bump_sphere
        x: 0.82
        "y": 0.52
        mesh: sphere
        material: materials/bumped.material.yaml
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
        material: materials/floor.material.yaml
`
	files := parityMemFS{
		"textures/normal.png":  normalPNG,
		"textures/checker.png": checkerPNG,
		"materials/gold.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#e8be5a'\nmetallic: 0.92\nroughness: 0.24\n",
		),
		"materials/bumped.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#ffffff'\ntexture: textures/checker.png\nmetallic: 0.08\nroughness: 0.45\nnormalMap:\n  texture: textures/normal.png\n  scale: 1.2\n",
		),
		"materials/floor.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#485060'\nmetallic: 0.1\nroughness: 0.85\n",
		),
	}
	return buildParityYAMLScene("pbr_normal", "PBR metallic/roughness + procedural normal map", sceneYAML, files, aspect, core.RGB(0x182030))
}

func buildParityMaterialLobesScene(aspect float32) (BackendParityScene, error) {
	const sceneYAML = `version: 4
name: ParityMaterialLobes
environment:
  sky:
    kind: gradient
    zenith: "#304870"
    horizon: "#b8cce0"
    ground: "#1c2028"
  iblIntensity: 0.6
  tonemapping: aces
layers:
  - name: world
    objects:
      - id: cam
        "y": 0.85
        posZ: 3.9
        rotX: -0.14
        camera:
          projection: perspective
          fov: 42
          current: true
      - id: key
        rotX: -0.35
        rotY: 1.15
        light:
          kind: directional
          color: "#fff8ee"
          intensity: 3.2
      - id: rim
        rotX: -0.25
        rotY: -2.2
        light:
          kind: directional
          color: "#b4d2ff"
          intensity: 1.8
      - id: clearcoat_ball
        x: -1.12
        "y": 0.5
        mesh: sphere
        material: materials/clearcoat.material.yaml
      - id: sheen_ball
        x: 0
        "y": 0.5
        mesh: sphere
        material: materials/sheen.material.yaml
      - id: sss_ball
        x: 1.12
        "y": 0.5
        mesh: sphere
        material: materials/subsurface.material.yaml
      - id: floor
        scaleX: 10
        scaleZ: 10
        mesh: plane
        material: materials/floor.material.yaml
`
	files := parityMemFS{
		"materials/clearcoat.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#8e1018'\nmetallic: 0.55\nroughness: 0.6\nclearcoat: 1.0\nclearcoatRoughness: 0.05\n",
		),
		"materials/sheen.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#243058'\nroughness: 0.85\nsheen:\n  color: '#ffe6c8'\n  strength: 0.95\n  roughness: 0.38\n",
		),
		"materials/subsurface.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#e8c4a8'\nroughness: 0.58\nsubsurface:\n  amount: 0.72\n  color: '#ff4830'\n  radius: 0.08\n",
		),
		"materials/floor.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#343a46'\nroughness: 0.9\n",
		),
	}
	return buildParityYAMLScene("material_lobes", "Clearcoat + sheen + subsurface material lobes", sceneYAML, files, aspect, core.RGB(0x141822))
}

func buildParityIBLCSMSshadowsScene(aspect float32) (BackendParityScene, error) {
	const sceneYAML = `version: 4
name: ParityIBLCSMS
environment:
  sky:
    kind: gradient
    zenith: "#3a78e8"
    horizon: "#ffe2b0"
    ground: "#2c241e"
  iblIntensity: 0.85
  ambientIntensity: 0.1
  tonemapping: aces
layers:
  - name: world
    objects:
      - id: cam
        "y": 2.1
        posZ: 4.8
        rotX: -0.34
        camera:
          projection: perspective
          fov: 48
          far: 80
          current: true
      - id: sun
        rotX: -0.85
        rotY: 0.62
        light:
          kind: directional
          color: "#fff4de"
          intensity: 3.4
          shadows: true
          shadow:
            cascades: 4
            maxDistance: 24
            opacity: 0.85
      - id: ground
        scaleX: 30
        scaleZ: 30
        mesh: plane
        material: materials/ground.material.yaml
      - id: pillar
        x: -0.95
        "y": 0.9
        posZ: -0.6
        scaleX: 0.75
        scaleY: 1.8
        scaleZ: 0.75
        mesh: box
        material: materials/stone.material.yaml
      - id: chrome_orb
        x: 0.9
        "y": 0.72
        posZ: -0.2
        scaleX: 1.15
        scaleY: 1.15
        scaleZ: 1.15
        mesh: sphere
        material: materials/chrome.material.yaml
      - id: low_block
        x: 0.15
        "y": 0.35
        posZ: 1.1
        rotY: 0.45
        scaleX: 0.9
        scaleY: 0.7
        scaleZ: 0.6
        mesh: box
        material: materials/terracotta.material.yaml
`
	files := parityMemFS{
		"materials/ground.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#b8b0a0'\nroughness: 0.88\n",
		),
		"materials/stone.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#7a8290'\nroughness: 0.72\n",
		),
		"materials/chrome.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#d8e4f4'\nmetallic: 0.95\nroughness: 0.15\n",
		),
		"materials/terracotta.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#c85e3c'\nroughness: 0.62\n",
		),
	}
	s, err := buildParityYAMLScene("ibl_csm_shadows", "IBL + 4-cascade CSM directional shadows", sceneYAML, files, aspect, core.RGB(0x284878))
	if err != nil {
		return BackendParityScene{}, err
	}
	s.ShadowResolution = 128
	return s, nil
}

func buildParityCutoutTransmissionScene(aspect float32) (BackendParityScene, error) {
	// Procedural cutout lattice (transparent holes inside solid foliage-green frame).
	const texSize = 32
	cutImg := image.NewNRGBA(image.Rect(0, 0, texSize, texSize))
	stripeImg := image.NewNRGBA(image.Rect(0, 0, texSize, texSize))
	for y := range texSize {
		for x := range texSize {
			// Vertical colorful stripes for the backdrop wall so refraction & cutout holes read clearly.
			// Both outer border columns (x=0 and x=texSize-1) share the same light neutral color to work
			// around https://github.com/nsgo-dev/nsgo/issues/5247 (NSGo v0.7.0 software 2D bilinear
			// sampler clamps instead of wrapping under AddressRepeat at the u=0/1 seam).
			var sc color.NRGBA
			switch {
			case x < 2 || x >= texSize-2:
				sc = color.NRGBA{R: 235, G: 235, B: 242, A: 255}
			case ((x-2)/4)%4 == 0:
				sc = color.NRGBA{R: 224, G: 68, B: 62, A: 255}
			case ((x-2)/4)%4 == 1:
				sc = color.NRGBA{R: 245, G: 205, B: 70, A: 255}
			case ((x-2)/4)%4 == 2:
				sc = color.NRGBA{R: 48, G: 168, B: 196, A: 255}
			default:
				sc = color.NRGBA{R: 235, G: 235, B: 242, A: 255}
			}
			stripeImg.SetNRGBA(x, y, sc)

			// Punch circular cutout holes into an opaque green card.
			dx := float64(x%16) - 7.5
			dy := float64(y%16) - 7.5
			if dx*dx+dy*dy < 22 {
				cutImg.SetNRGBA(x, y, color.NRGBA{R: 40, G: 160, B: 75, A: 0})
			} else {
				cutImg.SetNRGBA(x, y, color.NRGBA{R: 54, G: 184, B: 92, A: 255})
			}
		}
	}
	cutPNG, err := parityEncodePNG(cutImg)
	if err != nil {
		return BackendParityScene{}, err
	}
	stripePNG, err := parityEncodePNG(stripeImg)
	if err != nil {
		return BackendParityScene{}, err
	}

	const sceneYAML = `version: 4
name: ParityCutoutTransmission
environment:
  sky:
    kind: gradient
    zenith: "#305894"
    horizon: "#d4e6f8"
    ground: "#20242c"
  iblIntensity: 0.75
  tonemapping: aces
layers:
  - name: world
    objects:
      - id: cam
        "y": 0.75
        posZ: 3.3
        rotX: -0.06
        camera:
          projection: perspective
          fov: 46
          current: true
      - id: key
        rotX: -0.55
        rotY: 0.45
        light:
          kind: directional
          color: "#fff8ec"
          intensity: 2.8
      - id: backdrop
        "y": 0.9
        posZ: -1.8
        rotX: 1.5707963
        scaleX: 5.5
        scaleZ: 3.2
        mesh: plane
        material: materials/stripes.material.yaml
      - id: cutout_card
        x: -0.78
        "y": 0.72
        posZ: 0.2
        rotX: 1.5707963
        scaleX: 1.25
        scaleZ: 1.25
        mesh: plane
        material: materials/cutout.material.yaml
      - id: glass_orb
        x: 0.76
        "y": 0.72
        posZ: 0.25
        scaleX: 1.15
        scaleY: 1.15
        scaleZ: 1.15
        mesh: sphere
        material: materials/glass.material.yaml
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
        material: materials/floor.material.yaml
`
	files := parityMemFS{
		"textures/cutout.png":  cutPNG,
		"textures/stripes.png": stripePNG,
		"materials/stripes.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#ffffff'\ntexture: textures/stripes.png\nroughness: 0.75\ndoubleSided: true\n",
		),
		"materials/cutout.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#ffffff'\ntexture: textures/cutout.png\nroughness: 0.65\ndoubleSided: true\nalpha:\n  mode: cutout\n  cutoff: 0.5\n",
		),
		"materials/glass.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#e4f6ff'\nroughness: 0.06\ntransmission: 0.92\nior: 1.45\n",
		),
		"materials/floor.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#3a404c'\nroughness: 0.85\n",
		),
	}
	return buildParityYAMLScene("cutout_transmission", "Alpha cutout (AlphaModeMask) + refractive transmission", sceneYAML, files, aspect, core.RGB(0x182436))
}

func buildParitySkinnedMorphScene(aspect float32) (BackendParityScene, error) {
	root := scene3d.NewNode("root")

	// 2-bone skeleton with base joint at origin and upper joint at Y=1.0 bent 38 degrees.
	j0 := scene3d.NewNode("root_bone")
	j1 := scene3d.NewNode("upper_bone")
	j1.SetPosition(math3d.Vec3{Y: 1.0})
	j0.AddChild(j1)
	root.AddChild(j0)
	ibms := []math3d.Mat4{
		math3d.Mat4Identity(),
		math3d.Translate(math3d.Vec3{Y: -1.0}),
	}
	// Apply posed bend to upper bone.
	j1.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, -0.66))

	// Procedural segmented cylinder with smooth skin weights and 2 morph targets.
	const (
		slices = 18
		stacks = 10
		radius = float32(0.32)
		height = float32(2.0)
	)
	var (
		mesh       render3d.Mesh
		skinJoints [][4]uint16
		skinWts    []math3d.Vec4
		bulgePos   []math3d.Vec3
		bulgeNrm   []math3d.Vec3
		flarePos   []math3d.Vec3
	)
	for iy := 0; iy <= stacks; iy++ {
		v := float32(iy) / float32(stacks)
		y := v * height
		w1 := float32(math.Min(1, math.Max(0, float64((v-0.25)/0.5))))
		w0 := 1 - w1
		midBulge := float32(math.Sin(float64(v) * math.Pi))
		topFlare := v * v
		for ix := 0; ix <= slices; ix++ {
			u := float32(ix) / float32(slices)
			ang := float64(u) * 2 * math.Pi
			cx, sz := float32(math.Cos(ang)), float32(math.Sin(ang))
			n := math3d.Vec3{X: cx, Z: sz}
			mesh.Positions = append(mesh.Positions, math3d.Vec3{X: cx * radius, Y: y, Z: sz * radius})
			mesh.Normals = append(mesh.Normals, n)
			mesh.UVs = append(mesh.UVs, math3d.Vec2{X: u, Y: v})
			skinJoints = append(skinJoints, [4]uint16{0, 1, 0, 0})
			skinWts = append(skinWts, math3d.Vec4{X: w0, Y: w1})
			bulgePos = append(bulgePos, math3d.Vec3{X: cx * 0.22 * midBulge, Z: sz * 0.22 * midBulge})
			bulgeNrm = append(bulgeNrm, n.Scale(0.18*midBulge))
			flarePos = append(flarePos, math3d.Vec3{X: cx * 0.28 * topFlare, Y: 0.12 * topFlare, Z: sz * 0.28 * topFlare})
		}
	}
	stride := uint32(slices + 1)
	for iy := 0; iy < stacks; iy++ {
		for ix := 0; ix < slices; ix++ {
			a := uint32(iy)*stride + uint32(ix)
			b := a + 1
			c := a + stride
			d := c + 1
			mesh.Indices = append(mesh.Indices, a, b, c, b, d, c)
		}
	}

	charNode := scene3d.NewNode("skinned_column")
	charNode.SetPosition(math3d.Vec3{X: -0.25, Y: 0, Z: 0})
	root.AddChild(charNode)
	charDraw := &Drawable{
		Object: "skinned_column",
		Node:   charNode,
		Shadow: render3d.ShadowOn,
		Skin: &Skin{
			Name:        "column_rig",
			Joints:      []*scene3d.Node{j0, j1},
			InverseBind: ibms,
		},
		Parts: []Part{{
			Mesh: mesh,
			Skin: &PartSkin{
				Joints:  skinJoints,
				Weights: skinWts,
			},
			Material: Material{
				BaseColor:   math3d.Vec4{X: 0.28, Y: 0.68, Z: 0.88, W: 1},
				Metallic:    0.18,
				Roughness:   0.42,
				DoubleSided: true,
			},
		}},
	}
	if err := charDraw.SetMorphTargets(0, []MorphTarget{
		{Name: "bulge", Positions: bulgePos, Normals: bulgeNrm},
		{Name: "flare", Positions: flarePos},
	}); err != nil {
		return BackendParityScene{}, err
	}
	if err := charDraw.SetMorphWeights([]float32{0.85, 0.55}); err != nil {
		return BackendParityScene{}, err
	}

	// Floor plane to ground the deformed mesh.
	floorNode := scene3d.NewNode("floor")
	root.AddChild(floorNode)
	const fh = float32(4.0)
	floorDraw := &Drawable{
		Object: "floor",
		Node:   floorNode,
		Shadow: render3d.ShadowOff,
		Parts: []Part{{
			Mesh: render3d.Mesh{
				Positions: []math3d.Vec3{
					{X: -fh, Z: fh}, {X: fh, Z: fh}, {X: fh, Z: -fh}, {X: -fh, Z: -fh},
				},
				Normals: []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1}},
				UVs:     []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
				Indices: []uint32{0, 1, 2, 0, 2, 3},
			},
			Material: Material{
				BaseColor: math3d.Vec4{X: 0.34, Y: 0.36, Z: 0.42, W: 1},
				Roughness: 0.88,
			},
		}},
	}

	sunNode := scene3d.NewNode("sun")
	sunNode.SetRotation(math3d.QuatFromEuler(-0.72, 0.55, 0))
	root.AddChild(sunNode)
	sunLight := &Light{
		Object: "sun",
		Node:   sunNode,
		Doc: sceneformat.LightDoc{
			Kind:      sceneformat.LightDirectional,
			Color:     "#fff4e0",
			Intensity: sceneformat.Float32(3.0),
			Shadows:   true,
		},
	}

	hdrCube, err := render3d.NewHDRCubemap(2)
	if err != nil {
		return BackendParityScene{}, err
	}
	for face := range 6 {
		for i := range hdrCube.Faces[face] {
			hdrCube.Faces[face][i] = [3]float32{0.18, 0.26, 0.42}
		}
	}
	var sh render3d.IrradianceSH
	sh.Coeff[0] = [3]float32{0.18, 0.24, 0.36}

	built := &Built{
		Nodes3D: sceneformat.Nodes3D{
			Layers:  map[string]*scene3d.Node{"world": root},
			Objects: map[string]*scene3d.Node{"skinned_column": charNode, "floor": floorNode, "sun": sunNode},
		},
		Drawables: []*Drawable{charDraw, floorDraw},
		Lights:    []*Light{sunLight},
		Environment: Environment{
			Present:       true,
			IBLIntensity:  0.65,
			IBLIrradiance: sh,
			IBLPrefilter:  hdrCube,
			SkyCubemap:    hdrCube,
			ToneMap:       render3d.ToneMapOptions{Exposure: 1.0, Operator: render3d.ToneMapACES},
		},
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.25, Y: 1.35, Z: 3.4}, math3d.DegToRad(45), aspect, 0.1, 40)
	cam.LookAt(math3d.Vec3{X: 0.15, Y: 0.95, Z: 0}, math3d.Vec3Up())
	return BackendParityScene{
		Name:             "skinned_morph",
		Category:         "Skinned + morph-target meshes",
		Built:            built,
		Camera:           cam,
		ClearColor:       core.RGB(0x1a2234),
		ShadowResolution: 256,
	}, nil
}

func buildParityToonOutlineScene(aspect float32) (BackendParityScene, error) {
	const sceneYAML = `version: 4
name: ParityToonOutline
environment:
  sky:
    kind: color
    color: "#d6e2f2"
  ambientColor: "#ffffff"
  ambientIntensity: 0.35
  tonemapping: none
layers:
  - name: world
    objects:
      - id: cam
        "y": 0.95
        posZ: 3.4
        rotX: -0.16
        camera:
          projection: perspective
          fov: 45
          current: true
      - id: sun
        rotX: -0.65
        rotY: 0.72
        light:
          kind: directional
          color: "#fff8eb"
          intensity: 2.6
      - id: toon_orb
        x: -0.78
        "y": 0.56
        mesh: sphere
        material: materials/toon_blue.material.yaml
      - id: toon_box
        x: 0.8
        "y": 0.55
        rotY: 0.52
        rotX: 0.2
        scaleX: 0.88
        scaleY: 0.88
        scaleZ: 0.88
        mesh: box
        material: materials/toon_gold.material.yaml
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
        material: materials/floor.material.yaml
`
	files := parityMemFS{
		"materials/toon_blue.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#4890e8'\nshading: toon\ntoon:\n  bands: 3\n  rim: 0.65\noutline:\n  color: '#101420'\n  width: 2.5\n  space: screen\n",
		),
		"materials/toon_gold.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#f0b848'\nshading: toon\ntoon:\n  bands: 4\n  rim: 0.45\noutline:\n  color: '#101420'\n  width: 2.5\n  space: screen\n",
		),
		"materials/floor.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#a8b6c8'\nroughness: 0.9\n",
		),
	}
	return buildParityYAMLScene("toon_outline", "Toon shading + inverted-hull screen-space outline", sceneYAML, files, aspect, core.RGB(0xd6e2f2))
}

func buildParityHDRBloomFXAAScene(aspect float32) (BackendParityScene, error) {
	whiteImg := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			whiteImg.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	whitePNG, err := parityEncodePNG(whiteImg)
	if err != nil {
		return BackendParityScene{}, err
	}

	const sceneYAML = `version: 4
name: ParityHDRBloomFXAA
environment:
  sky:
    kind: color
    color: "#070912"
  tonemapping: aces
  glow:
    intensity: 1.3
    threshold: 0.75
    softKnee: 0.5
    radius: 2
    halfRes: true
  antialiasing: fxaa
layers:
  - name: world
    objects:
      - id: cam
        "y": 0.9
        posZ: 3.6
        rotX: -0.15
        camera:
          projection: perspective
          fov: 45
          current: true
      - id: key
        rotX: -0.6
        rotY: 0.5
        light:
          kind: directional
          color: "#dce8ff"
          intensity: 1.8
      - id: neon_orb
        x: -0.68
        "y": 0.62
        mesh: sphere
        material: materials/hdr_neon.material.yaml
      - id: edge_box
        x: 0.78
        "y": 0.58
        rotY: 0.42
        rotZ: 0.28
        scaleX: 0.92
        scaleY: 0.92
        scaleZ: 0.92
        mesh: box
        material: materials/bright_edge.material.yaml
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
        material: materials/floor.material.yaml
`
	files := parityMemFS{
		"textures/white.png": whitePNG,
		"materials/hdr_neon.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#202024'\nemissive: '#ffb23c'\nemissiveMap:\n  texture: textures/white.png\n  strength: 4.5\nroughness: 0.35\n",
		),
		"materials/bright_edge.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#eef4ff'\nmetallic: 0.1\nroughness: 0.3\n",
		),
		"materials/floor.material.yaml": []byte(
			"type: material\nversion: 1\nbaseColor: '#242a38'\nmetallic: 0.2\nroughness: 0.65\n",
		),
	}
	s, err := buildParityYAMLScene("hdr_bloom_tonemap_fxaa", "HDR bloom + ACES tone map + FXAA post-processing", sceneYAML, files, aspect, core.RGB(0x070912))
	if err != nil {
		return BackendParityScene{}, err
	}
	s.UseHDRPost = true
	return s, nil
}
