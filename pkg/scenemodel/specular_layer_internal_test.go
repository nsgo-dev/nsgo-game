package scenemodel

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestSpecularLayerCompilesOnlyForLayeredParts draws parts without a specular layer and then parts with one, one of them normal-mapped, and checks that only the latter compile the specular-layer variants, that their feature uniform carries the layer and its map layers while the others keep the 80-byte one, and that the software GPU draws them without error.
func TestSpecularLayerCompilesOnlyForLayeredParts(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: cam
        posZ: 4
        camera: {current: true}
      - id: ball
        mesh: sphere
        material: materials/m.material.yaml
      - id: bumpy
        mesh: sphere
        x: 1.2
        material: materials/n.material.yaml
`))
	if err != nil {
		t.Fatal(err)
	}
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	var flat bytes.Buffer
	nm := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := 0; i < len(nm.Pix); i += 4 {
		nm.Pix[i], nm.Pix[i+1], nm.Pix[i+2], nm.Pix[i+3] = 128, 128, 255, 255
	}
	if err := png.Encode(&flat, nm); err != nil {
		t.Fatal(err)
	}
	build := func(edit func(m *Material)) *Built {
		b, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fstest.MapFS{
			"materials/m.material.yaml": {Data: []byte("type: material\nversion: 1\nroughness: 0.4\n")},
			"materials/n.material.yaml": {Data: []byte("type: material\nversion: 1\nroughness: 0.4\nnormalMap: {texture: textures/flat_n.png, scale: 1}\n")},
			"textures/flat_n.png":       {Data: flat.Bytes()},
		}))
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range b.Drawables {
			edit(&d.Parts[0].Material)
		}
		return b
	}
	draw := func(r *Renderer) {
		t.Helper()
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
	}
	white := math3d.Vec3{X: 1, Y: 1, Z: 1}

	// glTF's defaults spelled out on a rim part keep the plain feature pipelines and uniform.
	plain := build(func(m *Material) {
		m.Rim.Amount = 0.5
		m.Specular = MaterialSpecular{Enabled: true, Factor: 1, Color: white}
		m.Iridescence = MaterialIridescence{Factor: 1, IOR: 1.3}
	})
	plainR, err := NewRenderer(nil, sr.Device(), plain, RendererOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plainR.Close() })
	if ids := preparedPipelines(t, plainR, plain); ids["ball"] != featurePipelineBit || ids["bumpy"] != featurePipelineBit|normalMapPipelineBit {
		t.Fatalf("pipelines = %v, want ball=%d and bumpy=%d", ids, featurePipelineBit, featurePipelineBit|normalMapPipelineBit)
	}
	draw(plainR)
	for v := range plainR.featureLobePipes {
		for i, p := range plainR.featureLobePipes[v] {
			if p != nil {
				t.Fatalf("a part without a specular layer compiled featureLobePipes[%d][%d]", v, i)
			}
		}
	}
	for _, sm := range plainR.materials {
		if sm != nil && sm.featureBuf != nil && sm.featureBuf.Size() != featureUniformSize {
			t.Errorf("feature uniform of a part without a specular layer is %d bytes, want %d", sm.featureBuf.Size(), featureUniformSize)
		}
	}

	thickness := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := range thickness.Pix {
		thickness.Pix[i] = 200
	}
	layered := build(func(m *Material) {
		m.Specular = MaterialSpecular{Enabled: true, Factor: 0.5, Color: math3d.Vec3{X: 1, Y: 0.5, Z: 0.25}}
		m.Iridescence = MaterialIridescence{Factor: 1, IOR: 1.4, ThicknessMinimum: 100, ThicknessMaximum: 500}
		m.IridescenceThicknessTexture = &Texture{Name: "thickness", Image: thickness, Sampler: render3d.SamplerLinearRepeat()}
		m.IOR = 1.6
	})
	layeredR, err := NewRenderer(nil, sr.Device(), layered, RendererOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = layeredR.Close() })
	if ids := preparedPipelines(t, layeredR, layered); ids["ball"] != featurePipelineBit || ids["bumpy"] != featurePipelineBit|normalMapPipelineBit {
		t.Fatalf("pipelines = %v, want ball=%d and bumpy=%d", ids, featurePipelineBit, featurePipelineBit|normalMapPipelineBit)
	}
	draw(layeredR)
	for v := range layeredR.featureLobePipes {
		if got, want := layeredR.featureLobePipes[v][0] != nil, v == featureLobeVariant(false, false, true) || v == featureLobeVariant(false, true, true); got != want {
			t.Errorf("featureLobePipes[%d][0] compiled = %v, want %v", v, got, want)
		}
	}
	if layeredR.featurePipes[0] != nil || layeredR.featureNormalPipes[0] != nil {
		t.Error("specular-layer parts compiled the plain feature pipelines too")
	}
	f := func(b []byte, off int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b[off:])) }
	n := 0
	for _, sm := range layeredR.materials {
		if sm == nil || sm.featureBuf == nil {
			continue
		}
		n++
		if sm.featureBuf.Size() != specularLayerFeatureUniformSize {
			t.Errorf("feature uniform of a specular-layer part is %d bytes, want %d", sm.featureBuf.Size(), specularLayerFeatureUniformSize)
		}
		if sm.lobeMaps == nil || !sm.lobeMaps.specularLayer {
			t.Fatal("a specular-layer part has no specular-layer lobe maps")
		}
		// The thickness map is the array's only layer; the specular and iridescence factors have none.
		if got := sm.lobeMaps.layers; got != [lobeLayerCount]float32{lobeLayerIridescenceThickness: 1} {
			t.Errorf("lobe map layers = %v, want only the thickness in layer 1", got)
		}
	}
	if n != 2 {
		t.Fatalf("%d specular-layer materials, want 2", n)
	}
	var scratch [specularLayerFeatureUniformSize]byte
	m := layered.Drawables[0].Parts[0].Material
	enc := encodeFeatureUniform(m, scratch[:])
	encodeLobeMapLayers(enc, &lobeMapArray{specularLayer: true, layers: [lobeLayerCount]float32{lobeLayerIridescenceThickness: 1}})
	if len(enc) != specularLayerFeatureUniformSize {
		t.Fatalf("encodeFeatureUniform wrote %d bytes, want %d", len(enc), specularLayerFeatureUniformSize)
	}
	want := []float32{1, 0.5, 0.25, 0.5, 1, 1.4, 100, 500, 0.0532544, 0, 0, 1}
	for i, w := range want {
		if got := f(enc, featureUniformSize+4*i); !(math.Abs(float64(got-w)) <= 1e-6) {
			t.Errorf("spec_layer float %d = %v, want %v", i, got, w)
		}
	}
}

// TestRendererSwitchesToSpecularLayerVariantAfterBuild gives a part with sheen and anisotropy, and a plain part, a specular layer after Renderer.Add and checks that each moves to a material with the specular-layer feature uniform and lobe maps and a tinted draw buffer, takes later specular and iridescence changes in place, and draws its first picture again once the layer goes, the sheen part on an 80-byte feature uniform again (#5008, #5009).
func TestRendererSwitchesToSpecularLayerVariantAfterBuild(t *testing.T) {
	for _, tc := range []struct {
		name string
		mat  int
		buf  uint64
	}{{"sheen and anisotropy", 0, featureUniformSize}, {"plain", 1, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			built := buildMatSyncScene(t, matSyncGLTF(t, tc.mat, nil), "ball")
			mat := &built.Drawables[0].Parts[0].Material
			v := newMatSyncView(t, built, 96, 72)
			pr := v.record("ball")
			bufSize := func() uint64 {
				if b := v.r.materials[pr.matSlot].featureBuf; b != nil {
					return b.Size()
				}
				return 0
			}
			if got := bufSize(); got != tc.buf || v.r.materials[pr.matSlot].lobeMaps != nil {
				t.Fatalf("before the layer: %d-byte feature uniform, lobe maps %v, want %d bytes and none", got, v.r.materials[pr.matSlot].lobeMaps != nil, tc.buf)
			}
			first := v.frame()

			mat.Specular = MaterialSpecular{Enabled: true, Factor: 0.3, Color: math3d.Vec3{X: 1, Y: 0.6, Z: 0.3}}
			img := v.frame()
			sm := v.r.materials[pr.matSlot]
			if bufSize() != specularLayerFeatureUniformSize || sm.lobeMaps == nil || !sm.lobeMaps.specularLayer || !pr.tinted || v.r.materialRebinds != 1 {
				t.Fatalf("after the layer appears: %d-byte feature uniform, lobe maps %v, tinted %v, %d rebinds, want %d bytes, specular-layer lobe maps, a tinted draw buffer and 1 rebind", bufSize(), sm.lobeMaps != nil, pr.tinted, v.r.materialRebinds, specularLayerFeatureUniformSize)
			}
			if sm.key.features != makeMaterialFeatureKey(mat) {
				t.Error("the new material does not carry the live specular layer")
			}
			if n := matSyncPixelsDiffering(first, img, 0, 96, 1); n < 20 {
				t.Errorf("the layer changed only %d pixels, want at least 20", n)
			}

			mat.Specular.Factor = 0.8
			img2 := v.frame()
			mat.Iridescence = MaterialIridescence{Factor: 1, IOR: 1.3, ThicknessMinimum: 100, ThicknessMaximum: 400}
			img3 := v.frame()
			if v.r.materialFeatureUploads != 2 || v.r.materialRebinds != 1 {
				t.Errorf("specular and iridescence changes: %d uploads and %d rebinds, want 2 and 1", v.r.materialFeatureUploads, v.r.materialRebinds)
			}
			if matSyncPixelsDiffering(img, img2, 0, 96, 1) < 20 || matSyncPixelsDiffering(img2, img3, 0, 96, 1) < 20 {
				t.Error("a specular or iridescence change left the picture as it was")
			}

			mat.Specular, mat.Iridescence = MaterialSpecular{}, MaterialIridescence{}
			last := v.frame()
			// The plain part leaves the feature pipelines, so its material is re-keyed in place and keeps buffers it no longer binds; the other still draws sheen and must move back to an 80-byte feature uniform.
			if got := bufSize(); tc.buf != 0 && (got != tc.buf || v.r.materialRebinds != 2) {
				t.Errorf("after the layer goes: %d-byte feature uniform and %d rebinds, want %d bytes and 2", got, v.r.materialRebinds, tc.buf)
			}
			if !bytes.Equal(last.Pix, first.Pix) {
				t.Errorf("after the layer goes %d pixels differ from the first picture, want none", matSyncPixelsDiffering(first, last, 0, 96, 0))
			}
		})
	}
}
