package scenemodel_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// litDecalSize is the width and height of every lit decal image; the 1x1 decal covers its middle seventh.
const litDecalSize = 48

// litDecalTint is decalRed as an object tint, which gives a white receiver the decal's color as its base color.
const litDecalTint = "#dc1e1e"

// litDecalCamera looks straight down at the origin from 4 units up, with +Z toward the bottom of the image.
const litDecalCamera = `      - id: cam
        "y": 4
        rotX: -1.5708
        camera: {fov: 60, current: true}`

// litDecalSun is #3829's sun: directional, from 3 units up, tilted toward -Z.
const litDecalSun = `      - id: sun
        "y": 3
        rotX: -1.2
        light: {kind: directional, intensity: %g%s}`

// litDecalDoc is #3829's repro: no ambient light or sky, a sun of the given intensity (casting shadows when shadows is set), a white 8x8 ground (receiver adds its fields, such as a material or a tint), a decal of the given size when decal is non-empty (it adds fields to the decal record), and extra objects.
func litDecalDoc(t *testing.T, sun float32, shadows bool, receiver, decal string, size float32, extra ...string) *sceneformat.SceneDoc {
	t.Helper()
	sh := ""
	if shadows {
		sh = ", shadows: true"
	}
	objects := []string{litDecalCamera, fmt.Sprintf(litDecalSun, sun, sh), `      - id: ground
        scaleX: 8
        scaleZ: 8
        mesh: plane` + receiver}
	objects = append(objects, extra...)
	if decal != "" {
		objects = append(objects, fmt.Sprintf(`      - id: scorch
        "y": 0.5
        rotX: -1.5708
        decal: {texture: fx/scorch.png, size: [%g, %g, 2]%s}`, size, size, strings.TrimPrefix(decal, "-")))
	}
	return aovDoc(t, "backgroundColor: '#000000'\nenvironment: {ambientIntensity: 0}\n", objects)
}

// litDecalAssets holds the decal texture, a 2x2 decalRed image, a flat normal map and the receiver materials of TestLitDecalTakesReceiverLighting.
func litDecalAssets(t *testing.T) fstest.MapFS {
	t.Helper()
	solid := func(c color.NRGBA) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
		}
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	mat := func(extra string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 0.5\n" + extra)}
	}
	return fstest.MapFS{
		"fx/scorch.png":                     {Data: solid(decalRed)},
		"textures/flat.png":                 {Data: solid(color.NRGBA{R: 128, G: 128, B: 255, A: 255})},
		"materials/pbr.material.yaml":       mat(""),
		"materials/toon.material.yaml":      mat("shading: toon\n"),
		"materials/rim.material.yaml":       mat("rim:\n  amount: 0.3\n"),
		"materials/normal.material.yaml":    mat("normalMap:\n  texture: textures/flat.png\n"),
		"materials/rimnormal.material.yaml": mat("rim:\n  amount: 0.3\nnormalMap:\n  texture: textures/flat.png\n"),
	}
}

// renderLitDecal builds doc and renders it at litDecalSize with shading on a software GPU with or without storage buffers, as renderAOV does.
func renderLitDecal(t *testing.T, doc *sceneformat.SceneDoc, assets fstest.MapFS, shading scenemodel.Shading, storage bool) *image.RGBA {
	t.Helper()
	return renderLitDecalWith(t, doc, assets, scenemodel.BuildOptions{}, shading, storage)
}

// renderLitDecalWith is renderLitDecal building doc with opts.
func renderLitDecalWith(t *testing.T, doc *sceneformat.SceneDoc, assets fstest.MapFS, opts scenemodel.BuildOptions, shading scenemodel.Shading, storage bool) *image.RGBA {
	t.Helper()
	return renderLitDecalFrames(t, doc, assets, opts, storage, shading)
}

// renderLitDecalFrames is renderLitDecalWith drawing one frame in each of shadings in turn with the same renderer, and returns the last.
func renderLitDecalFrames(t *testing.T, doc *sceneformat.SceneDoc, assets fstest.MapFS, opts scenemodel.BuildOptions, storage bool, shadings ...scenemodel.Shading) *image.RGBA {
	t.Helper()
	built, err := scenemodel.BuildWith(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(assets), opts)
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}
	cam, ok := built.ActiveCamera(1)
	if !ok {
		t.Fatal("scene has no active camera")
	}
	probe := gpu.NewSoftwareRenderer(1, 1, gpu.FormatUndefined)
	features := probe.Device().Features()
	probe.Close()
	if !storage {
		features.StorageBuffers, features.StorageTextures, features.Compute = false, false, false
	}
	sr := gpu.NewSoftwareRendererFromConfig(litDecalSize, litDecalSize, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus, Features: new(features)})
	defer sr.Close()
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "litdecal", ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	}()
	r.SetViewport(litDecalSize, litDecalSize)
	for _, shading := range shadings {
		if err := r.SetShading(shading); err != nil {
			t.Fatalf("SetShading(%v): %v", shading, err)
		}
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		r.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x000000))}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
	}
	src := sr.Image()
	img := image.NewRGBA(src.Bounds())
	copy(img.Pix, src.Pix)
	return img
}

// litDecalChannelDiff returns the largest difference of any color channel between a and b over the square of side 2*r+1 around (x, y).
func litDecalChannelDiff(a, b *image.RGBA, x, y, r int) int {
	d := 0
	for yy := y - r; yy <= y+r; yy++ {
		for xx := x - r; xx <= x+r; xx++ {
			ca, cb := a.RGBAAt(xx, yy), b.RGBAAt(xx, yy)
			for _, v := range [...]int{int(ca.R) - int(cb.R), int(ca.G) - int(cb.G), int(ca.B) - int(cb.B)} {
				d = max(d, v, -v)
			}
		}
	}
	return d
}

// TestLitDecalTakesReceiverLighting renders #3829's repro on each kind of lit receiver, a PBR, toon, rim (feature), normal-mapped and normal-mapped rim material, on the storage-buffer and the fallback device: with the sun off the decal is as black as the ground, and with the sun at 1 it matches the same receiver tinted the decal's color, within the golden tolerance of 3 per channel.
func TestLitDecalTakesReceiverLighting(t *testing.T) {
	assets := litDecalAssets(t)
	const c = litDecalSize / 2
	for _, prof := range aovProfiles {
		for _, mat := range []string{"pbr", "toon", "rim", "normal", "rimnormal"} {
			receiver := "\n        material: materials/" + mat + ".material.yaml"
			dark := renderLitDecal(t, litDecalDoc(t, 0, false, receiver, "-", 1), assets, scenemodel.ShadingLit, prof.storage)
			if p := dark.RGBAAt(c, c); p.R > 2 || p.G > 2 || p.B > 2 {
				t.Errorf("%s %s: decal with the sun off is %v, want black", prof.name, mat, p)
			}
			lit := renderLitDecal(t, litDecalDoc(t, 1, false, receiver, "-", 1), assets, scenemodel.ShadingLit, prof.storage)
			ref := renderLitDecal(t, litDecalDoc(t, 1, false, receiver+"\n        tint: '"+litDecalTint+"'", "", 1), assets, scenemodel.ShadingLit, prof.storage)
			if d := litDecalChannelDiff(lit, ref, c, c, 2); d > 3 {
				t.Errorf("%s %s: decal %v differs from the receiver tinted %s, %v, by %d", prof.name, mat, lit.RGBAAt(c, c), litDecalTint, ref.RGBAAt(c, c), d)
			}
			// Roughness 0.5 adds a white specular term, so the lit red is less saturated than the texture.
			if p := lit.RGBAAt(c, c); p.R < 100 || int(p.R) < 2*int(p.G) || int(p.R) < 2*int(p.B) {
				t.Errorf("%s %s: decal with the sun at 1 is %v, want lit red", prof.name, mat, p)
			}
		}
	}
}

// litDecalShadowCaster is a thin slab floating at 1.7, outside the decal's box, whose shadow from litDecalSun crosses the top half of a 2x2 decal.
const litDecalShadowCaster = `      - id: slab
        "y": 1.7
        posZ: 1.8
        scaleX: 3
        scaleY: 0.1
        scaleZ: 2
        mesh: box`

// TestLitDecalDarkensInShadow puts a 2x2 decal half in a slab's shadow: in and out of the shadow it matches the ground tinted the decal's color within 3 per channel, and the shadowed half is far darker, on the storage-buffer and the fallback device.
func TestLitDecalDarkensInShadow(t *testing.T) {
	assets := litDecalAssets(t)
	// The slab's shadow on the ground covers rows 26 to 33; rows above 21 are lit.
	const x, shadowY, litY = litDecalSize / 2, 29, 17
	for _, prof := range aovProfiles {
		img := renderLitDecal(t, litDecalDoc(t, 1, true, "", "-", 2, litDecalShadowCaster), assets, scenemodel.ShadingLit, prof.storage)
		ref := renderLitDecal(t, litDecalDoc(t, 1, true, "\n        tint: '"+litDecalTint+"'", "", 2, litDecalShadowCaster), assets, scenemodel.ShadingLit, prof.storage)
		if prof.storage {
			assertReference(t, gametest.GoldenPath("", "decal_lit_shadow"), img)
		}
		for _, y := range []int{shadowY, litY} {
			if d := litDecalChannelDiff(img, ref, x, y, 1); d > 3 {
				t.Errorf("%s: decal at row %d is %v, the tinted ground %v: they differ by %d", prof.name, y, img.RGBAAt(x, y), ref.RGBAAt(x, y), d)
			}
		}
		if in, out := img.RGBAAt(x, shadowY), img.RGBAAt(x, litY); int(in.R)*2 > int(out.R) || out.R < 100 {
			t.Errorf("%s: decal is %v in the shadow and %v out of it, want it far darker in the shadow", prof.name, in, out)
		}
	}
}

// TestLitDecalUnlitShadingMatchesOverlay checks that ShadingUnlit draws a lit decal exactly as it draws one marked unlit, which takes the overlay path every decal took before #3829, on both devices.
func TestLitDecalUnlitShadingMatchesOverlay(t *testing.T) {
	assets := litDecalAssets(t)
	for _, prof := range aovProfiles {
		lit := renderLitDecal(t, litDecalDoc(t, 1, true, "", "-", 2, litDecalShadowCaster), assets, scenemodel.ShadingUnlit, prof.storage)
		overlay := renderLitDecal(t, litDecalDoc(t, 1, true, "", ", unlit: true", 2, litDecalShadowCaster), assets, scenemodel.ShadingUnlit, prof.storage)
		if !bytes.Equal(lit.Pix, overlay.Pix) {
			t.Errorf("%s: ShadingUnlit draws a lit decal differently from an unlit one", prof.name)
		}
	}
}

// TestUnlitDecalIgnoresLight checks the opt-in unlit decal: with the sun off it still draws its texture's red over the black ground.
func TestUnlitDecalIgnoresLight(t *testing.T) {
	img := renderLitDecal(t, litDecalDoc(t, 0, false, "", ", unlit: true", 1), litDecalAssets(t), scenemodel.ShadingLit, true)
	if p := img.RGBAAt(litDecalSize/2, litDecalSize/2); p != (color.RGBA{R: decalRed.R, G: decalRed.G, B: decalRed.B, A: 255}) {
		t.Fatalf("unlit decal with the sun off is %v, want its texture's %v", p, decalRed)
	}
}

// TestTerrainReceivesLitDecal projects a decal onto a flat terrain, which only lit decals reach: it turns the dirt under it red when the sun shines and black when it is off, on both devices.
func TestTerrainReceivesLitDecal(t *testing.T) {
	hm := world3d.NewHeightmap(9, 9, 1, 2)
	hm.Origin.X, hm.Origin.Z = -4, -4
	hmPNG, err := world3d.EncodeHeightmapPNG(hm)
	if err != nil {
		t.Fatalf("EncodeHeightmapPNG: %v", err)
	}
	assets := litDecalAssets(t)
	assets["worlds/flat.terrain.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nname: Flat\ncellSize: 1\nheightScale: 2\norigin: [-4, 0, -4]\nheightmap: worlds/flat_height.png\nlayers:\n  - name: dirt\n    color: [0.6, 0.6, 0.6]\n")}
	assets["worlds/flat_height.png"] = &fstest.MapFile{Data: hmPNG}
	doc := func(sun float32, decal bool) *sceneformat.SceneDoc {
		objects := []string{litDecalCamera, fmt.Sprintf(litDecalSun, sun, ""), "      - id: land\n        terrain: worlds/flat.terrain.yaml"}
		if decal {
			objects = append(objects, "      - id: scorch\n        \"y\": 0.5\n        rotX: -1.5708\n        decal: {texture: fx/scorch.png, size: [1, 1, 2]}")
		}
		return aovDoc(t, "backgroundColor: '#000000'\nenvironment: {ambientIntensity: 0}\n", objects)
	}
	const c = litDecalSize / 2
	for _, prof := range aovProfiles {
		bare := renderLitDecal(t, doc(1, false), assets, scenemodel.ShadingLit, prof.storage).RGBAAt(c, c)
		lit := renderLitDecal(t, doc(1, true), assets, scenemodel.ShadingLit, prof.storage).RGBAAt(c, c)
		dark := renderLitDecal(t, doc(0, true), assets, scenemodel.ShadingLit, prof.storage).RGBAAt(c, c)
		if bare.R != bare.G || bare.R < 40 {
			t.Fatalf("%s: bare terrain is %v, want lit grey dirt", prof.name, bare)
		}
		if !isDecalRed(lit) || lit.R >= decalRed.R {
			t.Errorf("%s: terrain under the decal is %v, want the decal's red lit below its texture's %v", prof.name, lit, decalRed)
		}
		if dark.R > 2 || dark.G > 2 || dark.B > 2 {
			t.Errorf("%s: terrain under the decal with the sun off is %v, want black", prof.name, dark)
		}
	}
}

// TestLitDecalInGPUViewProfiles draws #3829's repro in a gpu.View on the full profile and on the mobile forward profile (WebGL 2 / OpenGL ES 3.0, nsgotest.NoGPUCompute): the decal matches the ground tinted its color.
func TestLitDecalInGPUViewProfiles(t *testing.T) {
	assets := litDecalAssets(t)
	for _, prof := range []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", nil},
		{"mobile-forward-webgl2-gles3", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	} {
		t.Run(prof.name, func(t *testing.T) {
			render := func(doc *sceneformat.SceneDoc) color.RGBA {
				built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(assets))
				if err != nil {
					t.Fatalf("Build: %v", err)
				}
				cam, _ := built.ActiveCamera(1)
				var r *scenemodel.Renderer
				opts := append([]nsgotest.Option{nsgotest.Size(litDecalSize, litDecalSize), nsgotest.ManualFrames()}, prof.opts...)
				app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
					return gpu.View(cx, gpu.ViewProps{
						TestID:      "lit-decal-view",
						Style:       core.Style{Width: core.Pt(litDecalSize), Height: core.Pt(litDecalSize)},
						DepthFormat: gpu.FormatDepth24Plus,
						OnReady: func(dev *gpu.Device) {
							var err error
							if r, err = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{Label: "lit-decal-" + prof.name, DepthFormat: gpu.FormatDepth24Plus}); err != nil {
								t.Fatalf("NewRenderer: %v", err)
							}
						},
						OnFrame: func(frame *gpu.Frame) {
							if r == nil {
								return
							}
							fw, fh := frame.Size()
							r.SetViewport(float32(fw), float32(fh))
							if _, err := r.PrepareScene(cam); err != nil {
								t.Fatalf("PrepareScene: %v", err)
							}
							r.RecordShadows(frame)
							pass := frame.BeginRenderPass(gpu.RenderPassDesc{
								ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x000000))}},
								DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
							})
							r.Draw(pass)
							pass.End()
							frame.Submit()
						},
					})
				}, opts...)
				app.Advance(16 * time.Millisecond)
				img, err := app.GPUReadPixels("id:lit-decal-view")
				if err != nil {
					t.Fatalf("GPUReadPixels: %v", err)
				}
				return img.RGBAAt(img.Rect.Dx()/2, img.Rect.Dy()/2)
			}
			got := render(litDecalDoc(t, 1, false, "", "-", 1))
			want := render(litDecalDoc(t, 1, false, "\n        tint: '"+litDecalTint+"'", "", 1))
			for _, d := range [...]int{int(got.R) - int(want.R), int(got.G) - int(want.G), int(got.B) - int(want.B)} {
				if d > 3 || d < -3 {
					t.Fatalf("decal %v, ground tinted %s %v: want them within 3 per channel", got, litDecalTint, want)
				}
			}
			if !isDecalRed(got) {
				t.Fatalf("decal %v, want lit red", got)
			}
		})
	}
}

// TestLitDecalOnTransmissiveReceiver puts #3829's repro on a half-transmissive ground: with the sun off the decal is black, and half in a slab's shadow it matches the ground tinted the decal's color in and out of the shadow and is far darker in it, on the storage-buffer and the fallback device.
func TestLitDecalOnTransmissiveReceiver(t *testing.T) {
	assets := litDecalAssets(t)
	assets["materials/glass.material.yaml"] = &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 0.5\ntransmission: 0.5\n")}
	receiver := "\n        material: materials/glass.material.yaml"
	const x, shadowY, litY = litDecalSize / 2, 29, 17
	for _, prof := range aovProfiles {
		dark := renderLitDecal(t, litDecalDoc(t, 0, false, receiver, "-", 1), assets, scenemodel.ShadingLit, prof.storage)
		if p := dark.RGBAAt(x, x); p.R > 2 || p.G > 2 || p.B > 2 {
			t.Errorf("%s: decal on a transmissive ground with the sun off is %v, want black", prof.name, p)
		}
		img := renderLitDecal(t, litDecalDoc(t, 1, true, receiver, "-", 2, litDecalShadowCaster), assets, scenemodel.ShadingLit, prof.storage)
		ref := renderLitDecal(t, litDecalDoc(t, 1, true, receiver+"\n        tint: '"+litDecalTint+"'", "", 2, litDecalShadowCaster), assets, scenemodel.ShadingLit, prof.storage)
		for _, y := range []int{shadowY, litY} {
			if d := litDecalChannelDiff(img, ref, x, y, 1); d > 3 {
				t.Errorf("%s: decal at row %d is %v, the tinted transmissive ground %v: they differ by %d", prof.name, y, img.RGBAAt(x, y), ref.RGBAAt(x, y), d)
			}
		}
		// The ground transmits half its light, so the lit red is darker and, with the white specular term, less saturated than on an opaque ground.
		if in, out := img.RGBAAt(x, shadowY), img.RGBAAt(x, litY); int(in.R)*2 > int(out.R) || out.R < 60 || int(out.R) < 2*int(out.G) || int(out.R) < 2*int(out.B) {
			t.Errorf("%s: decal on a transmissive ground is %v in the shadow and %v out of it, want lit red far darker in the shadow", prof.name, in, out)
		}
	}
}

// litDecalLightmapAssets adds to assets a baked lightmap for doc's ground, saved as scenes/decal.scene.yaml: an 8x8 atlas whose first four rows hold 5% of the irradiance of the last four, so half the ground lies in a baked shadow. It returns the options that load it.
func litDecalLightmapAssets(t *testing.T, assets fstest.MapFS, doc *sceneformat.SceneDoc) scenemodel.BuildOptions {
	t.Helper()
	const side = 8
	irr := make([]math3d.Vec3, side*side)
	for i := range irr {
		v := float32(1)
		if i < side*side/2 {
			v = 0.05
		}
		irr[i] = math3d.Vec3{X: v, Y: v, Z: v}
	}
	rgbm, err := render3d.EncodeRGBMImage(irr, side, side, 8)
	if err != nil {
		t.Fatalf("EncodeRGBMImage: %v", err)
	}
	var lm bytes.Buffer
	if err := png.Encode(&lm, rgbm); err != nil {
		t.Fatal(err)
	}
	plane, err := scenemodel.PrimitiveMesh("plane")
	if err != nil {
		t.Fatalf("PrimitiveMesh: %v", err)
	}
	uv2, err := render3d.EncodeUV2Buffer(plane.UVs)
	if err != nil {
		t.Fatalf("EncodeUV2Buffer: %v", err)
	}
	sidecar, err := render3d.EncodeLightmapSidecar(&render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases:   []render3d.LightmapAtlasDoc{{ID: "atlas0", Path: "scenes/decal.lightmap_0.png", Width: side, Height: side, Encoding: "rgbm", RGBMMaxRange: 8}},
		Objects: []render3d.LightmapObjectDoc{{
			Object:    "ground",
			Atlas:     "atlas0",
			Scale:     render3d.LightmapVec2{1, 1},
			Intensity: 1,
			UV2:       render3d.LightmapUV2Doc{Source: render3d.LightmapUV2Bin, Buffer: "scenes/decal.uv2.bin", VertexCount: len(plane.UVs)},
		}},
	})
	if err != nil {
		t.Fatalf("EncodeLightmapSidecar: %v", err)
	}
	assets["scenes/decal.lightmaps.yaml"] = &fstest.MapFile{Data: sidecar}
	assets["scenes/decal.lightmap_0.png"] = &fstest.MapFile{Data: lm.Bytes()}
	assets["scenes/decal.uv2.bin"] = &fstest.MapFile{Data: uv2}
	return scenemodel.BuildOptions{ScenePath: "scenes/decal.scene.yaml"}
}

// TestLitDecalOnLightmappedReceiver puts a 2x2 decal across a lightmapped ground's baked shadow edge, with the sun off so only the lightmap lights it: on both sides it matches the ground whose material has the decal's color, and it is far darker on the shadowed side, on the storage-buffer and the fallback device.
func TestLitDecalOnLightmappedReceiver(t *testing.T) {
	// Rows 16 and 32 are 0.77 units either side of the edge, clear of the lightmap's filtering between its texel centers at -0.5 and 0.5, and inside the decal.
	const x, rowA, rowB = litDecalSize / 2, 16, 32
	for _, prof := range aovProfiles {
		render := func(receiver, decal string) *image.RGBA {
			assets := litDecalAssets(t)
			assets["materials/red.material.yaml"] = &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '" + litDecalTint + "'\nroughness: 0.5\n")}
			doc := litDecalDoc(t, 0, false, "\n        lightmap: {static: true}"+receiver, decal, 2)
			return renderLitDecalWith(t, doc, assets, litDecalLightmapAssets(t, assets, doc), scenemodel.ShadingLit, prof.storage)
		}
		img := render("", "-")
		ref := render("\n        material: materials/red.material.yaml", "")
		for _, y := range []int{rowA, rowB} {
			if d := litDecalChannelDiff(img, ref, x, y, 1); d > 3 {
				t.Errorf("%s: decal at row %d is %v, the red lightmapped ground %v: they differ by %d", prof.name, y, img.RGBAAt(x, y), ref.RGBAAt(x, y), d)
			}
		}
		in, out := img.RGBAAt(x, rowA), img.RGBAAt(x, rowB)
		if in.R > out.R {
			in, out = out, in
		}
		if int(in.R)*2 > int(out.R) || !isDecalRed(out) {
			t.Errorf("%s: decal on a lightmapped ground is %v in the baked shadow and %v out of it, want lit red far darker in the shadow", prof.name, in, out)
		}
	}
}

// TestLitDecalOwnerIsExact checks that a lit decal skips exactly the object that declares it: a ground whose ID has the same 24-bit object ID hash as the decal's object receives it, and the box of the object that declares it does not.
func TestLitDecalOwnerIsExact(t *testing.T) {
	const ground, mark = "rock6968", "rock34392"
	if scenemodel.ObjectIDColor(ground) != scenemodel.ObjectIDColor(mark) {
		t.Fatalf("%s and %s no longer share an object ID color", ground, mark)
	}
	assets := litDecalAssets(t)
	const c = litDecalSize / 2
	for _, prof := range aovProfiles {
		doc := aovDoc(t, "backgroundColor: '#000000'\nenvironment: {ambientIntensity: 0}\n", []string{
			litDecalCamera, fmt.Sprintf(litDecalSun, 1.0, ""),
			"      - id: " + ground + "\n        scaleX: 8\n        scaleZ: 8\n        mesh: plane",
			"      - id: " + mark + "\n        \"y\": 0.5\n        rotX: -1.5708\n        decal: {texture: fx/scorch.png, size: [1, 1, 2]}",
		})
		if p := renderLitDecal(t, doc, assets, scenemodel.ShadingLit, prof.storage).RGBAAt(c, c); !isDecalRed(p) {
			t.Errorf("%s: ground %q under the decal of %q is %v, want lit red", prof.name, ground, mark, p)
		}
		self := aovDoc(t, "backgroundColor: '#000000'\nenvironment: {ambientIntensity: 0}\n", []string{
			litDecalCamera, fmt.Sprintf(litDecalSun, 1.0, ""),
			"      - id: scorch\n        rotX: -1.5708\n        mesh: box\n        decal: {texture: fx/scorch.png, size: [1, 1, 2]}",
		})
		if p := renderLitDecal(t, self, assets, scenemodel.ShadingLit, prof.storage).RGBAAt(c, c); isDecalRed(p) || p.R < 40 || p.R != p.G {
			t.Errorf("%s: the top of a box inside its own decal is %v, want the lit white box", prof.name, p)
		}
	}
}

// TestLitDecalSkipsOwnFur checks that the fur of the object that declares a lit decal does not receive it, as the object's mesh does not: fur draws with the lit pipelines, so its draw uniform carries the owner tag too.
func TestLitDecalSkipsOwnFur(t *testing.T) {
	assets := litDecalAssets(t)
	for _, prof := range aovProfiles {
		doc := aovDoc(t, "backgroundColor: '#000000'\nenvironment: {ambientIntensity: 0}\n", []string{
			litDecalCamera, fmt.Sprintf(litDecalSun, 1.0, ""),
			`      - id: scorch
        rotX: -1.5708
        mesh: box
        fur: {count: 6000, seed: 3, length: 0.3, droop: 0.6, rootWidth: 0.03, tipWidth: 0.02, rootColor: "#ffffff", tipColor: "#ffffff"}
        decal: {texture: fx/scorch.png, size: [1, 1, 2]}`,
		})
		img := renderLitDecal(t, doc, assets, scenemodel.ShadingLit, prof.storage)
		red := 0
		for y := litDecalSize/2 - 3; y <= litDecalSize/2+3; y++ {
			for x := litDecalSize/2 - 3; x <= litDecalSize/2+3; x++ {
				if isDecalRed(img.RGBAAt(x, y)) {
					red++
				}
			}
		}
		if red > 0 {
			t.Errorf("%s: %d pixels of the furred box inside its own decal are decal red, want none", prof.name, red)
		}
	}
}
