package scenemodel_test

import (
	"bytes"
	"errors"
	"image"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// probeTestCube returns a size x size HDR cubemap lit brightly from +X in red and from -X in blue, with HDR radiance above 1.
func probeTestCube(t *testing.T, size int) *render3d.HDRCubemap {
	t.Helper()
	cm, err := render3d.NewHDRCubemap(size)
	if err != nil {
		t.Fatal(err)
	}
	for face := range 6 {
		for y := range size {
			for x := range size {
				c := [3]float32{0.05, 0.05 + float32(y)/float32(size)*0.2, 0.05}
				switch gpu.CubeFace(face) {
				case gpu.CubeFacePosX:
					c = [3]float32{6, 0.3, 0.2}
				case gpu.CubeFaceNegX:
					c = [3]float32{0.1, 0.4, 4}
				case gpu.CubeFacePosY:
					c[1] += float32(x) / float32(size)
				}
				cm.Set(gpu.CubeFace(face), x, y, c)
			}
		}
	}
	return cm
}

// probeScene returns a version 4 scene with a glossy metal sphere inside a reflection probe that names cubemap.
func probeScene(cubemap string) *sceneformat.SceneDoc {
	size := [3]float32{8, 8, 8}
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Probe KTX2",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#000000"},
			AmbientColor:     "#000000",
			AmbientIntensity: sceneformat.Float32(0),
			Tonemapping:      sceneformat.TonemapACES,
			Exposure:         sceneformat.Float32(1),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "orb", Y: 1, Mesh: sceneformat.MeshSphere, Material: "materials/chrome.material.yaml"},
				{ID: "probe", Y: 1, ReflectionProbe: &sceneformat.ReflectionProbeDoc{Size: &size, BoxProjection: sceneformat.Bool(false), Cubemap: cubemap}},
			},
		}},
	}
}

// writeProbeFiles writes the chrome material and files under dir and returns the project's Assets.
func writeProbeFiles(t *testing.T, dir string, files map[string][]byte) *scenemodel.Assets {
	t.Helper()
	files["materials/chrome.material.yaml"] = []byte("version: 1\ntype: material\nbaseColor: '#ffffff'\nmetallic: 1\nroughness: 0.35\n")
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return scenemodel.NewAssets(os.DirFS(dir))
}

func buildProbeScene(t *testing.T, doc *sceneformat.SceneDoc, assets scenemodel.ModelResolver) *scenemodel.Built {
	t.Helper()
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.ReflectionProbes) != 1 || built.ReflectionProbes[0].Prefiltered == nil {
		t.Fatalf("built %d reflection probes, want one baked", len(built.ReflectionProbes))
	}
	return built
}

func sameHDRCubemap(t *testing.T, name string, got, want *render3d.HDRCubemap) {
	t.Helper()
	if got.Size != want.Size || got.MipLevels() != want.MipLevels() {
		t.Fatalf("%s: size %d with %d mips, want %d with %d", name, got.Size, got.MipLevels(), want.Size, want.MipLevels())
	}
	for lvl := range want.MipLevels() {
		for face := range 6 {
			g, w := got.Faces[face], want.Faces[face]
			if lvl > 0 {
				g, w = got.Mips[lvl-1][face], want.Mips[lvl-1][face]
			}
			for i := range w {
				if g[i] != w[i] {
					t.Fatalf("%s: level %d face %d texel %d = %v, want %v", name, lvl, face, i, g[i], w[i])
				}
			}
		}
	}
}

func TestPrefilterReflectionProbeMatchesHDRLoad(t *testing.T) {
	var hdr bytes.Buffer
	if err := render3d.EncodeCubemapHDR(&hdr, probeTestCube(t, 48)); err != nil {
		t.Fatal(err)
	}
	assets := writeProbeFiles(t, t.TempDir(), map[string][]byte{"probes/room.hdr": hdr.Bytes()})
	built := buildProbeScene(t, probeScene("probes/room.hdr"), assets)

	cube, err := render3d.DecodeCubemapHDR(bytes.NewReader(hdr.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	pref, err := scenemodel.PrefilterReflectionProbe(cube, scenemodel.DefaultReflectionProbePrefilterOptions())
	if err != nil {
		t.Fatalf("PrefilterReflectionProbe: %v", err)
	}
	if pref.Size != 32 || pref.MipLevels() != 5 {
		t.Fatalf("default prefilter of a 48x48 cubemap is %dx%d with %d mips, want 32x32 with 5", pref.Size, pref.Size, pref.MipLevels())
	}
	sameHDRCubemap(t, "load vs PrefilterReflectionProbe", built.ReflectionProbes[0].Prefiltered, pref)

	// Zero options take the defaults; explicit ones bound the chain.
	zero, err := scenemodel.PrefilterReflectionProbe(cube, scenemodel.ReflectionProbePrefilterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	sameHDRCubemap(t, "zero options", zero, pref)
	small, err := scenemodel.PrefilterReflectionProbe(cube, scenemodel.ReflectionProbePrefilterOptions{MaxBaseSize: 8, MaxMipLevels: 9, SampleCount: 4})
	if err != nil {
		t.Fatal(err)
	}
	if small.Size != 8 || small.MipLevels() != 4 {
		t.Fatalf("bounded prefilter is %dx%d with %d mips, want 8x8 with 4", small.Size, small.Size, small.MipLevels())
	}
	if _, err := scenemodel.PrefilterReflectionProbe(nil, scenemodel.DefaultReflectionProbePrefilterOptions()); !errors.Is(err, render3d.ErrInvalidCubemap) {
		t.Fatalf("PrefilterReflectionProbe(nil) err = %v, want ErrInvalidCubemap", err)
	}
}

// TestKTX2ReflectionProbeLoadsWithoutPrefiltering builds a probe from a KTX2 cubemap whose levels are not what prefiltering would make, so the loaded chain can only match it if Build takes the file as-is.
func TestKTX2ReflectionProbeLoadsWithoutPrefiltering(t *testing.T) {
	src := probeTestCube(t, 64)
	src.Mips = make([][6][][3]float32, 2)
	for m, size := range []int{32, 16} {
		for face := range 6 {
			pix := make([][3]float32, size*size)
			for i := range pix {
				pix[i] = [3]float32{float32(m + 1), float32(face) * 0.5, 0.25}
			}
			src.Mips[m][face] = pix
		}
	}
	data, err := render3d.EncodeCubemapKTX2(src, ktx2.FloatOptions{Format: ktx2.FormatRGBA32F})
	if err != nil {
		t.Fatalf("EncodeCubemapKTX2: %v", err)
	}
	assets := writeProbeFiles(t, t.TempDir(), map[string][]byte{"probes/room.ktx2": data})
	rp := buildProbeScene(t, probeScene("probes/room.ktx2"), assets).ReflectionProbes[0]
	sameHDRCubemap(t, "RGBA32F probe", rp.Prefiltered, src)
	if rp.Cubemap == nil || rp.Cubemap.Size != 64 || rp.Cubemap.MipLevels() != 1 || &rp.Cubemap.Faces[0][0] != &rp.Prefiltered.Faces[0][0] {
		t.Fatalf("Cubemap is not the file's level 0: %+v", rp.Cubemap)
	}

	// A resolver without KTX2 support, a 2D texture and an 8-bit cubemap are refused.
	doc := probeScene("probes/room.ktx2")
	doc.Layers[0].Objects = doc.Layers[0].Objects[1:] // the probe alone
	if _, err := scenemodel.Build(doc, scene3d.NewScene().Root(), hdrOnlyResolver{}); err == nil {
		t.Error("Build with a resolver that is not a KTX2Resolver succeeded")
	}
	flat, err := ktx2.Encode(probeFaceImage(), ktx2.Options{})
	if err != nil {
		t.Fatal(err)
	}
	ldr, err := ktx2.EncodeCubemap([6]image.Image{probeFaceImage(), probeFaceImage(), probeFaceImage(), probeFaceImage(), probeFaceImage(), probeFaceImage()}, ktx2.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"2D": flat, "RGBA8 cubemap": ldr} {
		assets := scenemodel.NewAssets(fstest.MapFS{"probes/room.ktx2": {Data: data}})
		if _, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets); !errors.Is(err, render3d.ErrInvalidCubemap) {
			t.Errorf("%s probe cubemap: Build err = %v, want ErrInvalidCubemap", name, err)
		}
	}
}

// TestKTX2ReflectionProbeRendersLikeHDR renders the same metal sphere lit by a probe loaded from a .hdr strip and from the RGBA16F KTX2 cubemap PrefilterReflectionProbe and EncodeCubemapKTX2 make of it.
func TestKTX2ReflectionProbeRendersLikeHDR(t *testing.T) {
	var hdr bytes.Buffer
	if err := render3d.EncodeCubemapHDR(&hdr, probeTestCube(t, 32)); err != nil {
		t.Fatal(err)
	}
	cube, err := render3d.DecodeCubemapHDR(bytes.NewReader(hdr.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	pref, err := scenemodel.PrefilterReflectionProbe(cube, scenemodel.DefaultReflectionProbePrefilterOptions())
	if err != nil {
		t.Fatal(err)
	}
	baked, err := render3d.EncodeCubemapKTX2(pref, ktx2.FloatOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ktx2.Validate(baked); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	dir := t.TempDir()
	writeProbeFiles(t, dir, map[string][]byte{"probes/room.hdr": hdr.Bytes(), "probes/room.ktx2": baked})

	render := func(cubemap string) *image.RGBA {
		t.Helper()
		built := buildProbeScene(t, probeScene(cubemap), scenemodel.NewAssets(os.DirFS(dir)))
		sr := gpu.NewSoftwareRenderer(48, 48, gpu.FormatDepth24Plus)
		defer sr.Close()
		r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer r.Close()
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1, Z: 2.5}, math3d.DegToRad(50), 1, 0.1, 50)
		cam.LookAt(math3d.Vec3{X: 0, Y: 1, Z: 0}, math3d.Vec3Up())
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		r.RecordShadows(enc)
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.DrawSky(pass)
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("GPU error: %v", err)
		}
		return sr.Image()
	}

	fromHDR, fromKTX2 := render("probes/room.hdr"), render("probes/room.ktx2")
	var lit int
	for i := 0; i < len(fromHDR.Pix); i += 4 {
		for c := range 3 {
			if d := int(fromHDR.Pix[i+c]) - int(fromKTX2.Pix[i+c]); d < -2 || d > 2 {
				t.Fatalf("pixel %d channel %d: .hdr probe %d, .ktx2 probe %d", i/4, c, fromHDR.Pix[i+c], fromKTX2.Pix[i+c])
			}
		}
		if fromHDR.Pix[i] > 40 || fromHDR.Pix[i+2] > 40 {
			lit++
		}
	}
	if lit < 50 {
		t.Fatalf("only %d pixels show the probe's reflection, want the sphere lit by it", lit)
	}
}

// hdrOnlyResolver resolves models and HDR images but not KTX2 files.
type hdrOnlyResolver struct{}

func (hdrOnlyResolver) Model(string) (*gltf.Document, error) {
	return nil, errors.New("no models")
}

func (hdrOnlyResolver) HDR(string) (*render3d.HDRImage, error) {
	return nil, errors.New("no HDR images")
}

func probeFaceImage() *image.NRGBA {
	return image.NewNRGBA(image.Rect(0, 0, 4, 4))
}
