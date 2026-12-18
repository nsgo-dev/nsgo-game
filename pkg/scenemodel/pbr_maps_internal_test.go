package scenemodel

import (
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// docModels resolves every model path to one document.
type docModels struct{ doc *gltf.Document }

func (m docModels) Model(string) (*gltf.Document, error) { return m.doc, nil }

// TestRendererKeysMaterialsByTheirMaps adds the crate twice under one model path, once with its Wood material sampling an ORM and emissive map and once without, and checks the two get bind groups of their own and that removing each frees its textures once the last user is gone.
func TestRendererKeysMaterialsByTheirMaps(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "project", "models", "crate.glb"))
	if err != nil {
		t.Fatal(err)
	}
	load := func(maps bool) *gltf.Document {
		doc, err := gltf.Load(raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		if maps {
			for i := range doc.Materials {
				if doc.Materials[i].Name == "Wood" {
					doc.Materials[i].MetallicRoughnessTexture = &gltf.TextureRef{TextureIndex: 0}
					doc.Materials[i].OcclusionTexture = &gltf.TextureRef{TextureIndex: 0, Strength: 1}
					doc.Materials[i].EmissiveTexture = &gltf.TextureRef{TextureIndex: 0}
				}
			}
		}
		return doc
	}

	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	world := scene3d.NewScene()
	base, err := Build(&sceneformat.SceneDoc{Version: 2}, world.Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRenderer(nil, sr.Device(), base, RendererOptions{Label: "maps-key"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	whiteBytes := r.white.ByteSize()

	add := func(id string, maps bool) (Handle, *sharedMaterial) {
		n := scene3d.NewNode(id)
		_ = world.Root().AddChild(n)
		b, err := BuildObject(&sceneformat.ObjectDoc{ID: id, Model: "models/crate.glb"}, n, docModels{load(maps)})
		if err != nil {
			t.Fatalf("BuildObject %s: %v", id, err)
		}
		h, err := r.Add(b)
		if err != nil || !h.Ready() {
			t.Fatalf("Add %s: ready=%v err=%v", id, h.Ready(), err)
		}
		for _, pr := range r.handles[h.slot].parts {
			if pr.drawable.Node.Name == "Crate" {
				return h, r.materials[pr.matSlot]
			}
		}
		t.Fatalf("%s has no Crate part", id)
		return Handle{}, nil
	}
	hMaps, smMaps := add("mapped", true)
	hPlain, smPlain := add("plain", false)
	if smMaps == smPlain || smMaps.group == smPlain.group {
		t.Fatal("two Wood materials that differ only in their maps share a bind group")
	}
	mr, occ, em := smMaps.maps[materialMapMetallicRoughness].tex, smMaps.maps[materialMapOcclusion].tex, smMaps.maps[materialMapEmissive].tex
	if mr == nil || occ != mr || em == nil || em == mr || em != smMaps.tex {
		t.Fatalf("map textures mr=%p occ=%p em=%p base=%p, want one linear texture for metallic-roughness and occlusion and the sRGB base color texture for emission", mr, occ, em, smMaps.tex)
	}
	if mr.gpu.SRGB() || !em.gpu.SRGB() {
		t.Errorf("metallic-roughness sRGB=%v emissive sRGB=%v, want linear and sRGB", mr.gpu.SRGB(), em.gpu.SRGB())
	}
	if len(r.textures) != 2 || mr.refs != 2 || em.refs != 3 {
		t.Fatalf("textures=%d mr refs=%d sRGB refs=%d, want 2 textures, the linear one held twice and the sRGB one three times", len(r.textures), mr.refs, em.refs)
	}

	mrGPU := mr.gpu
	group := smMaps.group
	r.Remove(hMaps)
	if mrGPU.Valid() || group.Valid() {
		t.Error("the mapped material's bind group or linear texture outlived its last user")
	}
	if len(r.textures) != 1 || em.refs != 1 || !em.gpu.Valid() {
		t.Fatalf("after removing the mapped crate: textures=%d base refs=%d, want the plain crate's base color texture alone", len(r.textures), em.refs)
	}
	r.Remove(hPlain)
	if len(r.textures) != 0 || len(r.matByKey) != 0 || len(r.samplers) != 0 || r.residentTextureBytes != whiteBytes {
		t.Fatalf("after removing both: textures=%d mats=%d samplers=%d texture bytes=%d, want all freed", len(r.textures), len(r.matByKey), len(r.samplers), r.residentTextureBytes)
	}
}

// TestRendererAsyncUploadWaitsForEveryMap adds a box whose material has an ORM and an emissive map but no base color texture through an Uploader, and checks the material stays pending until both maps are uploaded and then binds them.
func TestRendererAsyncUploadWaitsForEveryMap(t *testing.T) {
	encode := func(c color.NRGBA) *fstest.MapFile {
		img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
		}
		var b strings.Builder
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		return &fstest.MapFile{Data: []byte(b.String())}
	}
	assets := NewAssets(fstest.MapFS{
		"textures/orm.png":          encode(color.NRGBA{R: 200, G: 100, B: 50, A: 255}),
		"textures/glow.png":         encode(color.NRGBA{R: 255, G: 255, B: 255, A: 255}),
		"materials/m.material.yaml": {Data: []byte("type: material\nversion: 1\normMap: textures/orm.png\nemissiveMap:\n  texture: textures/glow.png\n")},
	})

	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	u := render3d.NewUploader(nil, sr.Device(), render3d.UploaderOptions{BytesPerFrame: 256, ChunkBytes: 128, Workers: 2})
	t.Cleanup(func() { _ = u.Close() })
	world := scene3d.NewScene()
	base, err := Build(&sceneformat.SceneDoc{Version: 2}, world.Root(), assets)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRenderer(nil, sr.Device(), base, RendererOptions{Label: "maps-async", Uploader: u})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })

	n := scene3d.NewNode("box")
	_ = world.Root().AddChild(n)
	b, err := BuildObject(&sceneformat.ObjectDoc{ID: "box", Mesh: sceneformat.MeshBox, Material: "materials/m.material.yaml"}, n, assets)
	if err != nil {
		t.Fatal(err)
	}
	h, err := r.Add(b)
	if err != nil {
		t.Fatal(err)
	}
	sm := r.materials[r.handles[h.slot].parts[0].matSlot]
	if sm.state != resPending || sm.group != nil {
		t.Fatalf("material state %v with group %v before any upload, want pending with no bind group", sm.state, sm.group)
	}
	// The uploader decodes on worker goroutines, so step until the handle is ready or a deadline passes.
	deadline := time.Now().Add(10 * time.Second)
	for !h.Ready() && h.Err() == nil {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for uploads (pending=%d)", u.Pending())
		}
		u.Step()
		if !sm.texturesReady() && sm.state != resPending {
			t.Fatalf("material state %v while a map is still uploading", sm.state)
		}
		time.Sleep(time.Millisecond)
	}
	if !h.Ready() || h.Err() != nil {
		t.Fatalf("handle ready=%v err=%v after uploads", h.Ready(), h.Err())
	}
	mr, em := sm.maps[materialMapMetallicRoughness].tex, sm.maps[materialMapEmissive].tex
	if sm.state != resReady || sm.group == nil || mr == nil || em == nil || mr.state != resReady || em.state != resReady {
		t.Fatalf("material state %v group %v maps %v %v, want ready and bound to both uploaded maps", sm.state, sm.group, mr, em)
	}
	if mr.gpu.SRGB() || !em.gpu.SRGB() {
		t.Errorf("ORM sRGB=%v emissive sRGB=%v, want linear and sRGB", mr.gpu.SRGB(), em.gpu.SRGB())
	}
}

func TestRedChannelMatchesNRGBAModel(t *testing.T) {
	r := image.Rect(-2, 3, 9, 10)
	gray := image.NewGray(r)
	nrgba := image.NewNRGBA(r)
	rgba := image.NewRGBA(r)
	ycbcr := image.NewYCbCr(r, image.YCbCrSubsampleRatio420)
	gray16 := image.NewGray16(r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			v := uint8(37*x + 11*y)
			gray.SetGray(x, y, color.Gray{Y: v})
			nrgba.SetNRGBA(x, y, color.NRGBA{R: v, G: v / 2, B: 3, A: uint8(23 * y)})
			a := uint8(29*x + 7*y)
			rgba.SetRGBA(x, y, color.RGBA{R: min(v, a), G: 0, B: 0, A: a})
			gray16.SetGray16(x, y, color.Gray16{Y: uint16(v) * 251})
		}
	}
	for i := range ycbcr.Y {
		ycbcr.Y[i] = uint8(13 * i)
	}
	for i := range ycbcr.Cb {
		ycbcr.Cb[i], ycbcr.Cr[i] = uint8(41*i), uint8(255-17*i)
	}
	sub := image.Rect(0, 4, 7, 9)
	for _, img := range []image.Image{gray, nrgba, rgba, ycbcr, gray16, gray.SubImage(sub), nrgba.SubImage(sub), rgba.SubImage(sub), ycbcr.SubImage(sub)} {
		b := img.Bounds()
		got := redChannel(img)
		if len(got) != b.Dx()*b.Dy() {
			t.Fatalf("%T %v: %d values, want %d", img, b, len(got), b.Dx()*b.Dy())
		}
		for y := range b.Dy() {
			for x := range b.Dx() {
				want := color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA).R
				if g := got[y*b.Dx()+x]; g != want {
					t.Fatalf("%T %v at (%d, %d): red %d, want %d", img, b, x, y, g, want)
				}
			}
		}
	}
}

func TestEncodeDrawUniformClampsOcclusionStrength(t *testing.T) {
	tex := &Texture{Name: "occ"}
	u := render3d.PBRDrawUniform{ObjectID: 0x123456}
	var dst [render3d.PBRDrawUniformSize]byte
	for _, tc := range []struct {
		name string
		mat  Material
		want float32
	}{
		{"no texture ignores strength", Material{OcclusionStrength: 0.7}, 0},
		{"in range", Material{OcclusionTexture: tex, OcclusionStrength: 0.4}, 0.4},
		{"negative clamps to 0", Material{OcclusionTexture: tex, OcclusionStrength: -0.5}, 0},
		{"above 1 clamps to 1", Material{OcclusionTexture: tex, OcclusionStrength: 2.5}, 1},
		{"NaN clamps to 0", Material{OcclusionTexture: tex, OcclusionStrength: float32(math.NaN())}, 0},
		{"pos inf clamps to 1", Material{OcclusionTexture: tex, OcclusionStrength: float32(math.Inf(1))}, 1},
		{"neg inf clamps to 0", Material{OcclusionTexture: tex, OcclusionStrength: float32(math.Inf(-1))}, 0},
	} {
		out := encodeDrawUniform(&u, &tc.mat, dst[:])
		if gotID := binary.LittleEndian.Uint32(out[184:]); gotID != u.ObjectID {
			t.Errorf("%s: ObjectID = %#x, want %#x", tc.name, gotID, u.ObjectID)
		}
		got := math.Float32frombits(binary.LittleEndian.Uint32(out[drawOcclusionStrengthOffset:]))
		if got != tc.want {
			t.Errorf("%s: encoded occlusion strength = %v, want %v", tc.name, got, tc.want)
		}
	}
}
