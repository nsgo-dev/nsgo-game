package scenemodel_test

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func encodeEncodedTextureTestJPEG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeTestUncompressedPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// encodeTestWebP builds a valid 1x1 lossless VP8L WebP image with pixel c.
func encodeTestWebP(c color.NRGBA) []byte {
	var bits uint64
	var nbits uint
	var stream []byte
	writeBits := func(val uint32, n uint) {
		bits |= uint64(val) << nbits
		nbits += n
		for nbits >= 8 {
			stream = append(stream, byte(bits))
			bits >>= 8
			nbits -= 8
		}
	}
	writeBits(0, 1)
	writeBits(0, 1)
	writeBits(0, 1)
	for _, sym := range []uint32{uint32(c.G), uint32(c.R), uint32(c.B), uint32(c.A), 0} {
		writeBits(1, 1)
		writeBits(0, 1)
		writeBits(1, 1)
		writeBits(sym, 8)
	}
	if nbits > 0 {
		stream = append(stream, byte(bits))
	}

	vp8l := make([]byte, 0, 5+len(stream))
	vp8l = append(vp8l, 0x2f)
	vp8l = binary.LittleEndian.AppendUint32(vp8l, uint32(1<<28))
	vp8l = append(vp8l, stream...)

	chunkPadded := len(vp8l)
	if chunkPadded%2 != 0 {
		chunkPadded++
	}
	out := make([]byte, 0, 12+8+chunkPadded)
	out = append(out, "RIFF"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(4+8+chunkPadded))
	out = append(out, "WEBP"...)
	out = append(out, "VP8L"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(vp8l)))
	out = append(out, vp8l...)
	if len(vp8l)%2 != 0 {
		out = append(out, 0)
	}
	return out
}

func makeEncodedTextureBuilt(t *testing.T, baseColor, emissive, normal *scenemodel.Texture) *scenemodel.Built {
	t.Helper()
	mesh, err := mesh3d.BoxMesh(1, 1, 1, 1, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	scene := scene3d.NewScene()
	node := scene3d.NewNode("cube")
	scene.Root().AddChild(node)
	mat := scenemodel.Material{
		Name:             "mat",
		BaseColor:        math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		Roughness:        1,
		BaseColorTexture: baseColor,
		EmissiveTexture:  emissive,
		NormalTexture:    normal,
		NormalScale:      1,
	}
	if emissive != nil {
		mat.Emissive = math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	return &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{{
			Object: "cube",
			Node:   node,
			Parts: []scenemodel.Part{{
				Mesh:       mesh,
				MeshID:     1,
				Material:   mat,
				MaterialID: 1,
			}},
		}},
	}
}

func TestExportGLBPreservesEncodedGLTFTextures(t *testing.T) {
	jpgBytes := encodeEncodedTextureTestJPEG(t, 4, 4, color.RGBA{R: 210, G: 80, B: 40, A: 255})
	pngBytes := encodeTestUncompressedPNG(t, 4, 4, color.NRGBA{R: 40, G: 180, B: 90, A: 255})
	webpBytes := encodeTestWebP(color.NRGBA{R: 128, G: 128, B: 255, A: 255})

	// Seed a source GLB containing JPEG, uncompressed PNG, and WebP textures.
	seed := makeEncodedTextureBuilt(t,
		&scenemodel.Texture{Name: "albedo", Encoded: &scenemodel.EncodedImage{Bytes: jpgBytes, MimeType: "image/jpeg"}, Sampler: render3d.SamplerLinearRepeat()},
		&scenemodel.Texture{Name: "emissive", Encoded: &scenemodel.EncodedImage{Bytes: pngBytes, MimeType: "image/png"}, Sampler: render3d.SamplerLinearRepeat()},
		&scenemodel.Texture{Name: "normal", Encoded: &scenemodel.EncodedImage{Bytes: webpBytes, MimeType: "image/webp"}, Sampler: render3d.SamplerLinearRepeat()},
	)
	srcGLB := exportBytes(t, seed, scenemodel.ExportOptions{})

	// Import the GLB through scenemodel.Build and export it unchanged.
	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "prop", Model: "models/prop.glb"}},
		}},
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{
		"models/prop.glb": {Data: srcGLB},
	}))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 1 {
		t.Fatalf("unexpected drawables: %d", len(built.Drawables))
	}
	partMat := built.Drawables[0].Parts[0].Material
	if partMat.BaseColorTexture == nil || partMat.BaseColorTexture.Encoded == nil || partMat.BaseColorTexture.Encoded.MimeType != "image/jpeg" {
		t.Fatalf("BaseColorTexture.Encoded = %+v, want image/jpeg", partMat.BaseColorTexture)
	}
	if partMat.EmissiveTexture == nil || partMat.EmissiveTexture.Encoded == nil || partMat.EmissiveTexture.Encoded.MimeType != "image/png" {
		t.Fatalf("EmissiveTexture.Encoded = %+v, want image/png", partMat.EmissiveTexture)
	}
	if partMat.NormalTexture == nil || partMat.NormalTexture.Encoded == nil || partMat.NormalTexture.Encoded.MimeType != "image/webp" {
		t.Fatalf("NormalTexture.Encoded = %+v, want image/webp", partMat.NormalTexture)
	}

	outGLB := exportBytes(t, built, scenemodel.ExportOptions{})
	doc, err := gltf.Load(outGLB, nil)
	if err != nil {
		t.Fatalf("gltf.Load exported GLB: %v", err)
	}
	if !slices.Contains(doc.ExtensionsUsed, gltf.ExtTextureWebP) || !slices.Contains(doc.ExtensionsRequired, gltf.ExtTextureWebP) {
		t.Fatalf("extensionsUsed=%v extensionsRequired=%v, want %s in both", doc.ExtensionsUsed, doc.ExtensionsRequired, gltf.ExtTextureWebP)
	}
	if len(doc.Materials) != 1 {
		t.Fatalf("materials = %d, want 1", len(doc.Materials))
	}
	gm := doc.Materials[0]

	checkSlot := func(label string, ti *gltf.TextureRef, wantMIME string, wantBytes []byte, wantWebP bool) {
		t.Helper()
		if ti == nil || ti.TextureIndex < 0 || ti.TextureIndex >= len(doc.Textures) {
			t.Fatalf("%s: missing texture info %+v", label, ti)
		}
		tex := doc.Textures[ti.TextureIndex]
		if wantWebP {
			if tex.Source != -1 || tex.WebPSource < 0 {
				t.Fatalf("%s: texture = %+v, want EXT_texture_webp WebPSource with Source=-1", label, tex)
			}
		} else if tex.Source < 0 || tex.WebPSource != -1 {
			t.Fatalf("%s: texture = %+v, want core Source with WebPSource=-1", label, tex)
		}
		imgIdx := tex.ImageIndex()
		if gotMIME := doc.Images[imgIdx].MimeType; gotMIME != wantMIME {
			t.Fatalf("%s: mimeType = %q, want %q", label, gotMIME, wantMIME)
		}
		gotBytes, err := doc.ImageBytes(imgIdx)
		if err != nil {
			t.Fatalf("%s: ImageBytes: %v", label, err)
		}
		if !bytes.Equal(gotBytes, wantBytes) {
			t.Fatalf("%s: exported bytes differ (got %d bytes, want %d bytes)", label, len(gotBytes), len(wantBytes))
		}
	}

	checkSlot("baseColor", gm.BaseColorTexture, "image/jpeg", jpgBytes, false)
	checkSlot("emissive", gm.EmissiveTexture, "image/png", pngBytes, false)
	checkSlot("normal", gm.NormalTexture, "image/webp", webpBytes, true)
}

func TestExportGLBPreservesEncodedFileTexturesAndReencodesChannelPacked(t *testing.T) {
	jpgBytes := encodeEncodedTextureTestJPEG(t, 4, 4, color.RGBA{R: 180, G: 120, B: 60, A: 255})
	pngBytes := encodeTestUncompressedPNG(t, 4, 4, color.NRGBA{R: 128, G: 128, B: 255, A: 255})
	webpBytes := encodeTestWebP(color.NRGBA{R: 20, G: 200, B: 220, A: 255})
	metalJPG := encodeEncodedTextureTestJPEG(t, 4, 4, color.RGBA{R: 200, G: 200, B: 200, A: 255})
	roughJPG := encodeEncodedTextureTestJPEG(t, 4, 4, color.RGBA{R: 100, G: 100, B: 100, A: 255})

	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: crate
        mesh: box
        material: materials/crate.material.yaml
`))
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"materials/crate.material.yaml": {Data: []byte(`type: material
version: 1
name: Crate
texture: textures/albedo.jpg
normalMap:
  texture: textures/normal.png
emissiveMap:
  texture: textures/emissive.webp
emissive: "#ffffff"
metallicMap: textures/metal.jpg
roughnessMap: textures/rough.jpg
metallic: 1
roughness: 1
`)},
		"textures/albedo.jpg":    {Data: jpgBytes},
		"textures/normal.png":    {Data: pngBytes},
		"textures/emissive.webp": {Data: webpBytes},
		"textures/metal.jpg":     {Data: metalJPG},
		"textures/rough.jpg":     {Data: roughJPG},
	}

	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	mat := built.Drawables[0].Parts[0].Material
	if mat.MetallicRoughnessTexture == nil || mat.MetallicRoughnessTexture.Encoded != nil {
		t.Fatalf("channel-packed MetallicRoughnessTexture.Encoded = %+v, want nil", mat.MetallicRoughnessTexture)
	}

	outGLB := exportBytes(t, built, scenemodel.ExportOptions{})
	loaded, err := gltf.Load(outGLB, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	gm := loaded.Materials[0]

	baseImg := loaded.Textures[gm.BaseColorTexture.TextureIndex].ImageIndex()
	if loaded.Images[baseImg].MimeType != "image/jpeg" {
		t.Fatalf("albedo mime = %q, want image/jpeg", loaded.Images[baseImg].MimeType)
	}
	if got, err := loaded.ImageBytes(baseImg); err != nil || !bytes.Equal(got, jpgBytes) {
		t.Fatalf("albedo bytes mismatch (err=%v)", err)
	}

	normImg := loaded.Textures[gm.NormalTexture.TextureIndex].ImageIndex()
	if loaded.Images[normImg].MimeType != "image/png" {
		t.Fatalf("normal mime = %q, want image/png", loaded.Images[normImg].MimeType)
	}
	if got, err := loaded.ImageBytes(normImg); err != nil || !bytes.Equal(got, pngBytes) {
		t.Fatalf("normal bytes mismatch (err=%v)", err)
	}

	emTex := loaded.Textures[gm.EmissiveTexture.TextureIndex]
	if emTex.WebPSource < 0 || emTex.Source != -1 {
		t.Fatalf("emissive texture = %+v, want EXT_texture_webp", emTex)
	}
	if loaded.Images[emTex.WebPSource].MimeType != "image/webp" {
		t.Fatalf("emissive mime = %q, want image/webp", loaded.Images[emTex.WebPSource].MimeType)
	}
	if got, err := loaded.ImageBytes(emTex.WebPSource); err != nil || !bytes.Equal(got, webpBytes) {
		t.Fatalf("emissive bytes mismatch (err=%v)", err)
	}

	mrImg := loaded.Textures[gm.MetallicRoughnessTexture.TextureIndex].ImageIndex()
	if loaded.Images[mrImg].MimeType != "image/png" {
		t.Fatalf("channel-packed metallicRoughness mime = %q, want image/png", loaded.Images[mrImg].MimeType)
	}
}

func TestExportGLBReencodesModifiedAndUnsupportedTextures(t *testing.T) {
	jpgBytes := encodeEncodedTextureTestJPEG(t, 4, 4, color.RGBA{R: 200, G: 50, B: 50, A: 255})
	pngBytes := encodeTestUncompressedPNG(t, 4, 4, color.NRGBA{R: 10, G: 20, B: 30, A: 255})

	// Build from a scene with a JPEG texture and an uncompressed PNG texture.
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: crate
        mesh: box
        material: materials/crate.material.yaml
`))
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"materials/crate.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Crate\ntexture: textures/albedo.jpg\nemissiveMap:\n  texture: textures/emissive.png\nemissive: '#ffffff'\n")},
		"textures/albedo.jpg":           {Data: jpgBytes},
		"textures/emissive.png":         {Data: pngBytes},
	}

	t.Run("resized image re-encodes as PNG", func(t *testing.T) {
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatal(err)
		}
		tex := built.Drawables[0].Parts[0].Material.BaseColorTexture
		resized := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		resized.SetNRGBA(0, 0, color.NRGBA{R: 99, G: 88, B: 77, A: 255})
		tex.Image = resized

		out := exportBytes(t, built, scenemodel.ExportOptions{})
		loaded, err := gltf.Load(out, nil)
		if err != nil {
			t.Fatal(err)
		}
		imgIdx := loaded.Textures[loaded.Materials[0].BaseColorTexture.TextureIndex].ImageIndex()
		if loaded.Images[imgIdx].MimeType != "image/png" {
			t.Fatalf("resized mime = %q, want image/png", loaded.Images[imgIdx].MimeType)
		}
		dec, err := loaded.DecodeImage(imgIdx)
		if err != nil {
			t.Fatal(err)
		}
		if dec.Bounds().Dx() != 2 || dec.Bounds().Dy() != 2 {
			t.Fatalf("resized bounds = %v, want 2x2", dec.Bounds())
		}
	})

	t.Run("in-place pixel mutation re-encodes as PNG", func(t *testing.T) {
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatal(err)
		}
		tex := built.Drawables[0].Parts[0].Material.EmissiveTexture
		wantPx := color.NRGBA{R: 250, G: 240, B: 230, A: 255}
		switch img := tex.Image.(type) {
		case *image.NRGBA:
			img.SetNRGBA(0, 0, wantPx)
		case *image.RGBA:
			img.SetRGBA(0, 0, color.RGBA{R: wantPx.R, G: wantPx.G, B: wantPx.B, A: wantPx.A})
		default:
			t.Fatalf("decoded PNG type = %T, want *image.NRGBA or *image.RGBA", tex.Image)
		}

		out := exportBytes(t, built, scenemodel.ExportOptions{})
		loaded, err := gltf.Load(out, nil)
		if err != nil {
			t.Fatal(err)
		}
		imgIdx := loaded.Textures[loaded.Materials[0].EmissiveTexture.TextureIndex].ImageIndex()
		gotBytes, err := loaded.ImageBytes(imgIdx)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(gotBytes, pngBytes) {
			t.Fatal("mutated PNG kept original bytes instead of re-encoding")
		}
		dec, err := loaded.DecodeImage(imgIdx)
		if err != nil {
			t.Fatal(err)
		}
		if got := color.NRGBAModel.Convert(dec.At(0, 0)).(color.NRGBA); got != wantPx {
			t.Fatalf("mutated pixel = %+v, want %+v", got, wantPx)
		}
	})

	t.Run("non-canonical image/jpg normalizes and unsupported MIME falls back to PNG", func(t *testing.T) {
		img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
		built := makeEncodedTextureBuilt(t,
			&scenemodel.Texture{
				Name:    "jpg-alias",
				Image:   img,
				Encoded: &scenemodel.EncodedImage{Bytes: jpgBytes, MimeType: " IMAGE/JPG "},
				Sampler: render3d.SamplerLinearRepeat(),
			},
			&scenemodel.Texture{
				Name:    "unsupported",
				Image:   img,
				Encoded: &scenemodel.EncodedImage{Bytes: []byte("GIF89a"), MimeType: "image/gif"},
				Sampler: render3d.SamplerLinearRepeat(),
			},
			nil,
		)
		out := exportBytes(t, built, scenemodel.ExportOptions{})
		loaded, err := gltf.Load(out, nil)
		if err != nil {
			t.Fatal(err)
		}
		gm := loaded.Materials[0]
		baseImg := loaded.Textures[gm.BaseColorTexture.TextureIndex].ImageIndex()
		if loaded.Images[baseImg].MimeType != "image/jpeg" {
			t.Fatalf("jpg-alias mime = %q, want image/jpeg", loaded.Images[baseImg].MimeType)
		}
		if got, err := loaded.ImageBytes(baseImg); err != nil || !bytes.Equal(got, jpgBytes) {
			t.Fatalf("jpg-alias bytes mismatch (err=%v)", err)
		}
		emImg := loaded.Textures[gm.EmissiveTexture.TextureIndex].ImageIndex()
		if loaded.Images[emImg].MimeType != "image/png" {
			t.Fatalf("unsupported mime fallback = %q, want image/png", loaded.Images[emImg].MimeType)
		}
	})
}

func TestExportGLBEncodedTexturesDeterministic(t *testing.T) {
	jpgBytes := encodeEncodedTextureTestJPEG(t, 4, 4, color.RGBA{R: 120, G: 200, B: 80, A: 255})
	pngBytes := encodeTestUncompressedPNG(t, 4, 4, color.NRGBA{R: 30, G: 60, B: 90, A: 255})
	webpBytes := encodeTestWebP(color.NRGBA{R: 255, G: 128, B: 64, A: 255})

	built := makeEncodedTextureBuilt(t,
		&scenemodel.Texture{Name: "albedo", Encoded: &scenemodel.EncodedImage{Bytes: jpgBytes, MimeType: "image/jpeg"}, Sampler: render3d.SamplerLinearRepeat()},
		&scenemodel.Texture{Name: "emissive", Encoded: &scenemodel.EncodedImage{Bytes: pngBytes, MimeType: "image/png"}, Sampler: render3d.SamplerLinearRepeat()},
		&scenemodel.Texture{Name: "normal", Encoded: &scenemodel.EncodedImage{Bytes: webpBytes, MimeType: "image/webp"}, Sampler: render3d.SamplerLinearRepeat()},
	)

	first := exportBytes(t, built, scenemodel.ExportOptions{})
	second := exportBytes(t, built, scenemodel.ExportOptions{})
	if !bytes.Equal(first, second) {
		t.Fatal("ExportGLB with encoded textures was not deterministic")
	}
}

func TestExportGLBEncodedTexturesReviewRegressions(t *testing.T) {
	jpgBytes := encodeEncodedTextureTestJPEG(t, 4, 4, color.RGBA{R: 180, G: 90, B: 40, A: 255})
	pngBytes := encodeTestUncompressedPNG(t, 4, 4, color.NRGBA{R: 10, G: 20, B: 30, A: 255})

	t.Run("empty MIME and parameterized MIME", func(t *testing.T) {
		built := makeEncodedTextureBuilt(t,
			&scenemodel.Texture{Name: "empty_mime", Encoded: &scenemodel.EncodedImage{Bytes: jpgBytes, MimeType: ""}, Sampler: render3d.SamplerLinearRepeat()},
			&scenemodel.Texture{Name: "param_mime", Encoded: &scenemodel.EncodedImage{Bytes: pngBytes, MimeType: "image/png; charset=binary"}, Sampler: render3d.SamplerLinearRepeat()},
			nil,
		)
		out := exportBytes(t, built, scenemodel.ExportOptions{})
		loaded, err := gltf.Load(out, nil)
		if err != nil {
			t.Fatal(err)
		}
		gm := loaded.Materials[0]
		baseImg := loaded.Textures[gm.BaseColorTexture.TextureIndex].ImageIndex()
		if loaded.Images[baseImg].MimeType != "image/jpeg" {
			t.Fatalf("empty mime fallback = %q, want image/jpeg", loaded.Images[baseImg].MimeType)
		}
		if got, err := loaded.ImageBytes(baseImg); err != nil || !bytes.Equal(got, jpgBytes) {
			t.Fatalf("empty mime bytes mismatch (err=%v)", err)
		}
		emImg := loaded.Textures[gm.EmissiveTexture.TextureIndex].ImageIndex()
		if loaded.Images[emImg].MimeType != "image/png" {
			t.Fatalf("param mime = %q, want image/png", loaded.Images[emImg].MimeType)
		}
		if got, err := loaded.ImageBytes(emImg); err != nil || !bytes.Equal(got, pngBytes) {
			t.Fatalf("param mime bytes mismatch (err=%v)", err)
		}
	})

	t.Run("deduplication separates encoded JPEG from raw PNG and merges identical encoded bytes", func(t *testing.T) {
		decJPG, _, err := image.Decode(bytes.NewReader(jpgBytes))
		if err != nil {
			t.Fatal(err)
		}
		built := makeEncodedTextureBuilt(t,
			&scenemodel.Texture{Name: "jpeg_enc_1", Image: decJPG, Encoded: &scenemodel.EncodedImage{Bytes: bytes.Clone(jpgBytes), MimeType: "image/jpeg"}, Sampler: render3d.SamplerLinearRepeat()},
			&scenemodel.Texture{Name: "jpeg_enc_2", Image: decJPG, Encoded: &scenemodel.EncodedImage{Bytes: bytes.Clone(jpgBytes), MimeType: "image/jpeg"}, Sampler: render3d.SamplerLinearRepeat()},
			&scenemodel.Texture{Name: "raw_pixels", Image: decJPG, Sampler: render3d.SamplerLinearRepeat()},
		)
		out := exportBytes(t, built, scenemodel.ExportOptions{})
		loaded, err := gltf.Load(out, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(loaded.Images) != 2 {
			t.Fatalf("images = %d, want 2 (1 deduplicated JPEG + 1 re-encoded PNG)", len(loaded.Images))
		}
		gm := loaded.Materials[0]
		if loaded.Textures[gm.BaseColorTexture.TextureIndex].ImageIndex() != loaded.Textures[gm.EmissiveTexture.TextureIndex].ImageIndex() {
			t.Fatal("identical encoded JPEG bytes did not deduplicate to one image")
		}
		normIdx := loaded.Textures[gm.NormalTexture.TextureIndex].ImageIndex()
		if loaded.Images[normIdx].MimeType != "image/png" {
			t.Fatalf("raw pixels image mime = %q, want image/png", loaded.Images[normIdx].MimeType)
		}
	})

	t.Run("Assets reuse detects prior in-place pixel mutation", func(t *testing.T) {
		doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: crate
        mesh: box
        material: materials/crate.material.yaml
`))
		if err != nil {
			t.Fatal(err)
		}
		fsys := fstest.MapFS{
			"materials/crate.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Crate\nemissiveMap:\n  texture: textures/emissive.png\nemissive: '#ffffff'\n")},
			"textures/emissive.png":         {Data: pngBytes},
		}
		assets := scenemodel.NewAssets(fsys)
		built1, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
		if err != nil {
			t.Fatal(err)
		}
		tex1 := built1.Drawables[0].Parts[0].Material.EmissiveTexture
		switch img := tex1.Image.(type) {
		case *image.NRGBA:
			img.SetNRGBA(0, 0, color.NRGBA{R: 250, G: 240, B: 230, A: 255})
		case *image.RGBA:
			img.SetRGBA(0, 0, color.RGBA{R: 250, G: 240, B: 230, A: 255})
		default:
			t.Fatalf("unexpected decoded image type %T", tex1.Image)
		}
		built2, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
		if err != nil {
			t.Fatal(err)
		}
		out := exportBytes(t, built2, scenemodel.ExportOptions{})
		loaded, err := gltf.Load(out, nil)
		if err != nil {
			t.Fatal(err)
		}
		imgIdx := loaded.Textures[loaded.Materials[0].EmissiveTexture.TextureIndex].ImageIndex()
		gotBytes, err := loaded.ImageBytes(imgIdx)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(gotBytes, pngBytes) {
			t.Fatal("reused Assets wrote stale original PNG bytes after in-place pixel mutation")
		}
	})
}
