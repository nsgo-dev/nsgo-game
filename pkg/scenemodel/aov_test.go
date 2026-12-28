package scenemodel_test

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const aovWidth, aovHeight = 160, 120

// aovReproObjects are #3241's repro scene: a camera, a shadow-casting sun, a ground plane, a crate and a ball.
var aovReproObjects = []string{
	`      - id: cam
        "y": 2
        posZ: 6
        rotX: -0.3
        camera:
          fov: 45
          near: 0.5
          far: 30
          current: true`,
	`      - id: sun
        "y": 5
        rotX: -0.9
        light:
          kind: directional
          intensity: 3
          shadows: true`,
	`      - id: ground
        scaleX: 10
        scaleZ: 10
        mesh: plane`,
	`      - id: crate
        x: -1
        "y": 0.5
        mesh: box`,
	`      - id: ball
        x: 1
        "y": 0.5
        mesh: sphere`,
}

// aovExtraObjects add what the auxiliary passes must ignore: a blended glass pane in front of the ball and a fog volume around the crate.
var aovExtraObjects = []string{
	`      - id: glass
        x: 1
        "y": 0.6
        posZ: 1.5
        scaleX: 1.2
        scaleY: 1.2
        scaleZ: 0.1
        mesh: box
        material: materials/glass.material.yaml`,
	`      - id: mist
        x: -1
        "y": 0.5
        scaleX: 2
        scaleY: 2
        scaleZ: 2
        fogVolume:
          shape: box
          density: 0.8
          color: '#ff00ff'`,
}

const aovFogEnvironment = `environment:
  fog:
    mode: exp
    color: '#ff8800'
    density: 0.2
`

var aovAssets = fstest.MapFS{
	"materials/glass.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Glass\nbaseColor: '#ff000080'\nalpha:\n  mode: blend\n")},
	"materials/two.material.yaml":   {Data: []byte("type: material\nversion: 1\nname: Two\nbaseColor: '#c08040'\ndoubleSided: true\n")},
}

func aovDoc(t *testing.T, environment string, objects []string) *sceneformat.SceneDoc {
	t.Helper()
	src := fmt.Sprintf("version: %d\nname: AOV\n%slayers:\n  - name: main\n    objects:\n%s\n", sceneformat.CurrentVersion, environment, strings.Join(objects, "\n"))
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v\n%s", err, src)
	}
	return doc
}

// aovProfiles are the storage-buffer device and the uniform-buffer fallback device (nsgotest.NoGPUCompute's capabilities) every auxiliary test renders on.
var aovProfiles = []struct {
	name    string
	storage bool
}{{"full", true}, {"no-gpu-compute", false}}

// renderAOV builds doc and renders it from its active camera with shading on a software GPU, with or without storage buffers, through RecordScene so fog volumes would be composited; setup, when set, runs on the renderer before PrepareScene.
func renderAOV(t *testing.T, doc *sceneformat.SceneDoc, assets fstest.MapFS, shading scenemodel.Shading, storage bool, setup func(*scenemodel.Renderer)) *image.RGBA {
	t.Helper()
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(assets))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(aovWidth) / aovHeight)
	if !ok {
		t.Fatal("scene has no active camera")
	}
	probe := gpu.NewSoftwareRenderer(1, 1, gpu.FormatUndefined)
	features := probe.Device().Features()
	probe.Close()
	if !storage {
		features.StorageBuffers, features.StorageTextures, features.Compute = false, false, false
	}
	sr := gpu.NewSoftwareRendererFromConfig(aovWidth, aovHeight, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus, Features: new(features)})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "aov", ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	if err := r.SetShading(shading); err != nil {
		t.Fatalf("SetShading(%v): %v", shading, err)
	}
	if setup != nil {
		setup(r)
	}
	r.SetViewport(aovWidth, aovHeight)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x3366ff))}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	img := image.NewRGBA(src.Bounds())
	copy(img.Pix, src.Pix)
	return img
}

func rgbOf(c core.Color) [3]uint8 {
	r, g, b, _ := c.Components()
	return [3]uint8{uint8(math.Round(float64(r) * 255)), uint8(math.Round(float64(g) * 255)), uint8(math.Round(float64(b) * 255))}
}

func pixelRGB(img *image.RGBA, x, y int) [3]uint8 {
	c := img.RGBAAt(x, y)
	return [3]uint8{c.R, c.G, c.B}
}

// decodeNormal maps a normal-pass pixel back from 0..255 to -1..1.
func decodeNormal(p [3]uint8) math3d.Vec3 {
	f := func(v uint8) float32 { return float32(v)/255*2 - 1 }
	return math3d.Vec3{X: f(p[0]), Y: f(p[1]), Z: f(p[2])}
}

func nearVec(a, b math3d.Vec3, tol float32) bool {
	return abs32(a.X-b.X) <= tol && abs32(a.Y-b.Y) <= tol && abs32(a.Z-b.Z) <= tol
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func TestShadingNamesAndObjectIDColor(t *testing.T) {
	for mode, want := range map[scenemodel.Shading]string{
		scenemodel.ShadingLit: "lit", scenemodel.ShadingUnlit: "unlit",
		scenemodel.ShadingDepth: "depth", scenemodel.ShadingNormal: "normal", scenemodel.ShadingObjectID: "id",
		scenemodel.ShadingObjectID + 1: "Shading(5)",
	} {
		if got := mode.String(); got != want {
			t.Errorf("Shading(%d).String() = %q, want %q", uint8(mode), got, want)
		}
	}
	// The low 24 bits of FNV-1a 32 of "crate" (0x175e9a40).
	if got, want := scenemodel.ObjectIDColor("crate"), core.RGBA(0x5e9a40, 1); got != want {
		t.Fatalf("ObjectIDColor(crate) = %#x, want %#x", uint32(got), uint32(want))
	}
	if scenemodel.ObjectIDColor("crate") == scenemodel.ObjectIDColor("ball") {
		t.Fatal("ObjectIDColor(crate) == ObjectIDColor(ball)")
	}
	// "bi4s9" hashes to 0x99000000 under FNV-1a 32, whose low 24 bits are the black background.
	if got := rgbOf(scenemodel.ObjectIDColor("bi4s9")); got == [3]uint8{} {
		t.Fatal("ObjectIDColor returned the black background color")
	}
	for _, id := range []string{"", "crate", "bi4s9"} {
		if _, _, _, a := scenemodel.ObjectIDColor(id).Components(); a != 1 {
			t.Errorf("ObjectIDColor(%q) alpha = %v, want 1", id, a)
		}
	}
}

// TestObjectIDShadingPixelsAreObjectColors checks #3241's acceptance for ShadingObjectID on both device profiles: every pixel is the background or exactly one object's ObjectIDColor, each object is visible, the output is byte-identical across runs, object order and profiles, and fog, fog volumes, a blended pane and shadows change nothing.
func TestObjectIDShadingPixelsAreObjectColors(t *testing.T) {
	want := map[[3]uint8]string{{}: "background"}
	for _, id := range []string{"ground", "crate", "ball"} {
		want[rgbOf(scenemodel.ObjectIDColor(id))] = id
	}
	var first *image.RGBA
	for _, prof := range aovProfiles {
		t.Run(prof.name, func(t *testing.T) {
			img := renderAOV(t, aovDoc(t, "", aovReproObjects), nil, scenemodel.ShadingObjectID, prof.storage, nil)
			seen := map[string]int{}
			for y := range aovHeight {
				for x := range aovWidth {
					p := pixelRGB(img, x, y)
					id, ok := want[p]
					if !ok {
						t.Fatalf("pixel (%d, %d) = %v is neither the background nor an object's ObjectIDColor", x, y, p)
					}
					seen[id]++
				}
			}
			for _, id := range []string{"background", "ground", "crate", "ball"} {
				if seen[id] == 0 {
					t.Errorf("%s covers no pixel", id)
				}
			}
			if again := renderAOV(t, aovDoc(t, "", aovReproObjects), nil, scenemodel.ShadingObjectID, prof.storage, nil); !bytes.Equal(img.Pix, again.Pix) {
				t.Error("a second render differs")
			}
			reversed := slices.Clone(aovReproObjects)
			slices.Reverse(reversed)
			if got := renderAOV(t, aovDoc(t, "", reversed), nil, scenemodel.ShadingObjectID, prof.storage, nil); !bytes.Equal(img.Pix, got.Pix) {
				t.Error("listing the objects in reverse order changes the image")
			}
			extras := append(slices.Clone(aovReproObjects), aovExtraObjects...)
			if got := renderAOV(t, aovDoc(t, aovFogEnvironment, extras), aovAssets, scenemodel.ShadingObjectID, prof.storage, nil); !bytes.Equal(img.Pix, got.Pix) {
				t.Error("fog, a fog volume or a blended part changes the image")
			}
			if first == nil {
				first = img
			} else if !bytes.Equal(first.Pix, img.Pix) {
				t.Error("the full and no-gpu-compute profiles differ")
			}
		})
	}
}

// TestDepthAndNormalShadingIgnoreFogBlendAndShadows checks that fog, a fog volume and a blended pane leave the depth and normal passes unchanged on both device profiles.
func TestDepthAndNormalShadingIgnoreFogBlendAndShadows(t *testing.T) {
	extras := append(slices.Clone(aovReproObjects), aovExtraObjects...)
	for _, shading := range []scenemodel.Shading{scenemodel.ShadingDepth, scenemodel.ShadingNormal} {
		for _, prof := range aovProfiles {
			t.Run(shading.String()+"/"+prof.name, func(t *testing.T) {
				plain := renderAOV(t, aovDoc(t, "", aovReproObjects), nil, shading, prof.storage, nil)
				got := renderAOV(t, aovDoc(t, aovFogEnvironment, extras), aovAssets, shading, prof.storage, nil)
				if !bytes.Equal(plain.Pix, got.Pix) {
					t.Error("fog, a fog volume or a blended part changes the image")
				}
			})
		}
	}
}

// TestAOVShadingGolden compares the depth, normal and id passes of #3241's repro scene with testdata/golden/aov_{depth,normal,id}.png. UPDATE_GOLDEN=1 rewrites the references.
func TestAOVShadingGolden(t *testing.T) {
	for _, shading := range []scenemodel.Shading{scenemodel.ShadingDepth, scenemodel.ShadingNormal, scenemodel.ShadingObjectID} {
		t.Run(shading.String(), func(t *testing.T) {
			img, err := scenemodel.RenderImage(aovDoc(t, "", aovReproObjects), nil, scenemodel.RenderImageOptions{Width: aovWidth, Height: aovHeight, Shading: shading})
			if err != nil {
				t.Fatalf("RenderImage: %v", err)
			}
			assertReference(t, gametest.GoldenPath("", "aov_"+shading.String()), img)
		})
	}
}

// aovWallObjects is a camera 5 m in front of a 4 m wide box whose near face is 4.5 m from it, with near 0.5 and far 20.
var aovWallObjects = []string{
	`      - id: cam
        posZ: 5
        camera:
          fov: 45
          near: 0.5
          far: 20
          current: true`,
	`      - id: wall
        scaleX: 4
        scaleY: 4
        mesh: box`,
}

// TestDepthShadingMapsViewDepth checks that the wall's near face at 4.5 m reads back the camera-range gray, that SetDepthRange changes the mapping, and that the background is black.
func TestDepthShadingMapsViewDepth(t *testing.T) {
	gray := func(near, far, depth float64) uint8 {
		return uint8(math.Round((1 - (depth-near)/(far-near)) * 255))
	}
	for _, prof := range aovProfiles {
		t.Run(prof.name, func(t *testing.T) {
			for _, tc := range []struct {
				name      string
				near, far float32
				want      uint8
			}{
				{"camera range", 0, 0, gray(0.5, 20, 4.5)},
				{"SetDepthRange", 1, 9, gray(1, 9, 4.5)},
			} {
				img := renderAOV(t, aovDoc(t, "", aovWallObjects), nil, scenemodel.ShadingDepth, prof.storage, func(r *scenemodel.Renderer) {
					r.SetDepthRange(tc.near, tc.far)
				})
				p := pixelRGB(img, aovWidth/2, aovHeight/2)
				if p[0] != p[1] || p[1] != p[2] {
					t.Errorf("%s: center pixel %v is not gray", tc.name, p)
				}
				if d := int(p[0]) - int(tc.want); d < -1 || d > 1 {
					t.Errorf("%s: center pixel = %d, want %d within 1", tc.name, p[0], tc.want)
				}
				if bg := pixelRGB(img, 0, 0); bg != [3]uint8{} {
					t.Errorf("%s: background = %v, want black", tc.name, bg)
				}
			}
		})
	}
}

// TestNormalShadingEncodesFaces checks that the crate's top face decodes to +Y and its camera-facing face to +Z, every crate pixel off its edges decodes to one of a box's face normals, and a double-sided plane seen from behind decodes to the flipped normal.
func TestNormalShadingEncodesFaces(t *testing.T) {
	const tol = 2.0 / 255 * 2
	crate := rgbOf(scenemodel.ObjectIDColor("crate"))
	axes := []math3d.Vec3{{X: 1}, {X: -1}, {Y: 1}, {Y: -1}, {Z: 1}, {Z: -1}}
	for _, prof := range aovProfiles {
		t.Run(prof.name, func(t *testing.T) {
			ids := renderAOV(t, aovDoc(t, "", aovReproObjects), nil, scenemodel.ShadingObjectID, prof.storage, nil)
			normals := renderAOV(t, aovDoc(t, "", aovReproObjects), nil, scenemodel.ShadingNormal, prof.storage, nil)
			if bg := pixelRGB(normals, 0, 0); bg != [3]uint8{0x80, 0x80, 0x80} {
				t.Errorf("background = %v, want (128, 128, 128)", bg)
			}
			top, front := 0, 0
			for y := 1; y < aovHeight-1; y++ {
				for x := 1; x < aovWidth-1; x++ {
					interior := true
					for _, d := range [][2]int{{0, 0}, {-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
						if pixelRGB(ids, x+d[0], y+d[1]) != crate {
							interior = false
						}
					}
					if !interior {
						continue
					}
					n := decodeNormal(pixelRGB(normals, x, y))
					if !slices.ContainsFunc(axes, func(a math3d.Vec3) bool { return nearVec(n, a, tol) }) {
						t.Fatalf("crate pixel (%d, %d) decodes to %v, not a box face normal", x, y, n)
					}
					if nearVec(n, math3d.Vec3{Y: 1}, tol) {
						top++
					}
					if nearVec(n, math3d.Vec3{Z: 1}, tol) {
						front++
					}
				}
			}
			if top == 0 || front == 0 {
				t.Errorf("crate shows %d top (+Y) and %d front (+Z) pixels, want both", top, front)
			}

			// A plane turned to face away from the camera shows only its back, which a double-sided material draws with the flipped normal.
			back := renderAOV(t, aovDoc(t, "", []string{aovWallObjects[0], `      - id: sheet
        rotX: -1.5707964
        scaleX: 4
        scaleZ: 4
        mesh: plane
        material: materials/two.material.yaml`}), aovAssets, scenemodel.ShadingNormal, prof.storage, nil)
			if n := decodeNormal(pixelRGB(back, aovWidth/2, aovHeight/2)); !nearVec(n, math3d.Vec3{Z: 1}, tol) {
				t.Errorf("back of the double-sided plane decodes to %v, want (0, 0, 1)", n)
			}
		})
	}
}

// TestSetShadingAuxiliaryAfterMirroredPart switches a renderer that already drew a mirrored part into each auxiliary shading, which must create that shading's mirrored pipelines and draw the part.
func TestSetShadingAuxiliaryAfterMirroredPart(t *testing.T) {
	doc := aovDoc(t, "", []string{aovWallObjects[0], `      - id: flipped
        scaleX: -1
        mesh: box`})
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, _ := built.ActiveCamera(float32(aovWidth) / aovHeight)
	sr := gpu.NewSoftwareRendererFromConfig(aovWidth, aovHeight, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "aov-mirror", ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	draw := func() *image.RGBA {
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x3366ff))}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return sr.Image()
	}
	r.SetViewport(aovWidth, aovHeight)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	draw()
	for _, shading := range []scenemodel.Shading{scenemodel.ShadingDepth, scenemodel.ShadingNormal, scenemodel.ShadingObjectID} {
		if err := r.SetShading(shading); err != nil {
			t.Fatalf("SetShading(%v): %v", shading, err)
		}
		// Draw records the last plan, with its mirrored part, before the next Prepare, and then the plan Prepare makes in the new shading.
		for _, step := range []string{"before Prepare", "after Prepare"} {
			if step == "after Prepare" {
				if _, err := r.PrepareScene(cam); err != nil {
					t.Fatalf("PrepareScene(%v): %v", shading, err)
				}
			}
			img := draw()
			if shading == scenemodel.ShadingObjectID {
				if got, want := pixelRGB(img, aovWidth/2, aovHeight/2), rgbOf(scenemodel.ObjectIDColor("flipped")); got != want {
					t.Errorf("%s: center pixel = %v, want the mirrored box's ObjectIDColor %v", step, got, want)
				}
			}
		}
	}
}

// TestAOVShadingDrawsTerrainAndFoliage renders a terrain with foliage in each auxiliary shading on both device profiles: the id pass holds only the background and the terrain object's ObjectIDColor (foliage belongs to it too), the depth pass is gray, and the normal pass decodes to unit normals facing up rather than lit colors.
func TestAOVShadingDrawsTerrainAndFoliage(t *testing.T) {
	hm := world3d.NewHeightmap(9, 9, 1, 2)
	hm.Origin = math3d.Vec3{X: -4, Y: 0, Z: -4}
	hmPNG, err := world3d.EncodeHeightmapPNG(hm)
	if err != nil {
		t.Fatalf("EncodeHeightmapPNG: %v", err)
	}
	assets := fstest.MapFS{
		"worlds/meadow.terrain.yaml": {Data: []byte(`version: 1
name: Meadow
cellSize: 1
heightScale: 2
origin: [-4, 0, -4]
heightmap: worlds/meadow_height.png
layers:
  - name: dirt
    color: [0.45, 0.32, 0.20]
foliage:
  - name: shrubs
    mesh: box
    material: materials/shrub.material.yaml
    density: 0.5
    minScale: 0.6
    maxScale: 0.9
    baseMaxDistance: 50
    seed: 7
    instances:
      - position: [0, 0]
        scale: 1.4
`)},
		"worlds/meadow_height.png":      {Data: hmPNG},
		"materials/shrub.material.yaml": {Data: []byte("type: material\nversion: 1\nname: shrub\nbaseColor: \"#22cc44\"\nroughness: 0.8\n")},
	}
	doc := aovDoc(t, "", []string{`      - id: cam
        "y": 4.5
        posZ: 7.5
        rotX: -0.55
        camera:
          fov: 45
          near: 0.1
          far: 60
          current: true`, `      - id: meadow
        terrain: worlds/meadow.terrain.yaml`})
	meadow := rgbOf(scenemodel.ObjectIDColor("meadow"))
	for _, prof := range aovProfiles {
		t.Run(prof.name, func(t *testing.T) {
			ids := renderAOV(t, doc, assets, scenemodel.ShadingObjectID, prof.storage, nil)
			depth := renderAOV(t, doc, assets, scenemodel.ShadingDepth, prof.storage, nil)
			normals := renderAOV(t, doc, assets, scenemodel.ShadingNormal, prof.storage, nil)
			covered := 0
			for y := range aovHeight {
				for x := range aovWidth {
					p := pixelRGB(ids, x, y)
					switch p {
					case [3]uint8{}:
						continue
					case meadow:
						covered++
					default:
						t.Fatalf("id pixel (%d, %d) = %v, want the background or the terrain's ObjectIDColor %v", x, y, p, meadow)
					}
					if d := pixelRGB(depth, x, y); d[0] != d[1] || d[1] != d[2] || d[0] == 0 {
						t.Fatalf("depth pixel (%d, %d) = %v, want a non-black gray", x, y, d)
					}
					n := decodeNormal(pixelRGB(normals, x, y))
					if l := n.Len(); !(l >= 0.97) || !(l <= 1.03) || !(n.Y >= -0.02) {
						t.Fatalf("normal pixel (%d, %d) decodes to %v, want a unit normal of a surface seen from above", x, y, n)
					}
				}
			}
			if covered < aovWidth*aovHeight/10 {
				t.Errorf("terrain covers %d id pixels, want at least a tenth of the image", covered)
			}
		})
	}
}
