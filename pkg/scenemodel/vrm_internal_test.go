package scenemodel

import (
	"image"
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestMToonPartGPULifecycleAndSharing(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()

	baseBuilt, err := Build(&sceneformat.SceneDoc{Version: 4}, scene3d.NewNode("empty"), nil)
	if err != nil {
		t.Fatalf("Build empty base: %v", err)
	}
	r, err := NewRenderer(nil, sr.Device(), baseBuilt, RendererOptions{
		ColorFormat: sr.Device().SurfaceFormat(),
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()

	whiteBytes := r.white.ByteSize()
	if r.residentBufferBytes != 0 || r.residentTextureBytes != whiteBytes {
		t.Fatalf("baseline resident bytes = (buf=%d, tex=%d), want (0, %d)", r.residentBufferBytes, r.residentTextureBytes, whiteBytes)
	}

	makeSolidTex := func(name string, w, h int, c color.NRGBA) *Texture {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				img.SetNRGBA(x, y, c)
			}
		}
		return &Texture{Name: name, Image: img, Sampler: render3d.SamplerLinearRepeat()}
	}
	shadeTex := makeSolidTex("shade", 8, 8, color.NRGBA{R: 0, G: 0, B: 255, A: 255})
	matcapTex := makeSolidTex("matcap", 2, 2, color.NRGBA{R: 0, G: 255, B: 0, A: 255})

	makeQuadBuilt := func(id string) *Built {
		s4 := float32(4)
		b, err := Build(&sceneformat.SceneDoc{
			Version: 4,
			Layers: []sceneformat.LayerDoc{{
				Name:    "main",
				Objects: []sceneformat.ObjectDoc{{ID: id, Mesh: "plane", RotX: 1.5707963, ScaleX: &s4, ScaleZ: &s4}},
			}},
		}, scene3d.NewNode("root_"+id), nil)
		if err != nil {
			t.Fatalf("Build %s: %v", id, err)
		}
		p := &b.Drawables[0].Parts[0]
		p.Material.Shading = MaterialToon
		p.Material.DoubleSided = true
		p.Material.BaseColor = math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
		p.Material.Toon = ToonShading{
			Bands:                2,
			ShadeColor:           math3d.Vec3{X: 1, Y: 1, Z: 1},
			ShadeMultiplyTexture: shadeTex,
			MatcapFactor:         math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5},
			MatcapTexture:        matcapTex,
		}
		return b
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, math3d.DegToRad(45), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	backLight := render3d.LightRig{
		Directional: []render3d.DirectionalLight{
			{Direction: math3d.Vec3{Z: 1}, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 1},
		},
	}

	b1 := makeQuadBuilt("m1")
	h1, err := r.Add(b1)
	if err != nil {
		t.Fatalf("Add 1: %v", err)
	}
	if _, err := r.Prepare(cam, backLight); err != nil {
		t.Fatalf("Prepare 1: %v", err)
	}
	if len(r.mtoonParts) != 1 || len(r.mtoonMapCache) != 1 {
		t.Fatalf("after Add 1: mtoonParts=%d mtoonMapCache=%d, want 1, 1", len(r.mtoonParts), len(r.mtoonMapCache))
	}
	mp1 := r.mtoonParts[&b1.Drawables[0].Parts[0]]
	if mp1 == nil || !mp1.group.Valid() || !mp1.uniform.Valid() || !mp1.maps.tex.Valid() {
		t.Fatal("mp1 GPU resources not valid after Prepare 1")
	}
	texBytesAfter1 := r.residentTextureBytes
	bufBytesAfter1 := r.residentBufferBytes
	if texBytesAfter1 <= whiteBytes || bufBytesAfter1 < mtoonUniformSize {
		t.Fatalf("after Add 1: resident bytes = (buf=%d, tex=%d), expected > (%d, %d)",
			bufBytesAfter1, texBytesAfter1, mtoonUniformSize, whiteBytes)
	}

	// Second part with identical mtoonTexKey must share the same texture_2d_array without growing residentTextureBytes.
	b2 := makeQuadBuilt("m2")
	h2, err := r.Add(b2)
	if err != nil {
		t.Fatalf("Add 2: %v", err)
	}
	if _, err := r.Prepare(cam, backLight); err != nil {
		t.Fatalf("Prepare 2: %v", err)
	}
	if len(r.mtoonParts) != 2 || len(r.mtoonMapCache) != 1 {
		t.Fatalf("after Add 2: mtoonParts=%d mtoonMapCache=%d, want 2, 1 (shared cache)", len(r.mtoonParts), len(r.mtoonMapCache))
	}
	if r.residentTextureBytes != texBytesAfter1 {
		t.Fatalf("shared mtoonTexKey grew residentTextureBytes from %d to %d", texBytesAfter1, r.residentTextureBytes)
	}
	if mp1.maps.refs != 2 {
		t.Fatalf("shared mtoon map refs = %d, want 2", mp1.maps.refs)
	}

	// Remove h1: mp1 closes, shared texture array stays valid for h2.
	r.Remove(h1)
	if mp1.group.Valid() || mp1.uniform.Valid() {
		t.Fatal("mp1 group/uniform stayed valid after Remove(h1)")
	}
	if !mp1.maps.tex.Valid() || mp1.maps.refs != 1 {
		t.Fatalf("shared mtoon map array state after Remove(h1): valid=%v refs=%d, want true, 1", mp1.maps.tex.Valid(), mp1.maps.refs)
	}

	// Remove h2: all GPU resources close and resident byte counters return to exact baseline.
	sharedTex := mp1.maps.tex
	r.Remove(h2)
	if sharedTex.Valid() {
		t.Fatal("shared mtoon map texture stayed valid after last user removed")
	}
	if len(r.mtoonParts) != 0 || len(r.mtoonMapCache) != 0 {
		t.Fatalf("after removing both: mtoonParts=%d mtoonMapCache=%d, want 0, 0", len(r.mtoonParts), len(r.mtoonMapCache))
	}
	if r.residentBufferBytes != 0 || r.residentTextureBytes != whiteBytes {
		t.Fatalf("after removing both: resident bytes = (buf=%d, tex=%d), want (0, %d)",
			r.residentBufferBytes, r.residentTextureBytes, whiteBytes)
	}

	// Re-Add b1 after removal: must rebuild fresh valid bindings and render blue shade + green matcap.
	h3, err := r.Add(b1)
	if err != nil {
		t.Fatalf("re-Add b1: %v", err)
	}
	if _, err := r.Prepare(cam, backLight); err != nil {
		t.Fatalf("Prepare re-Add: %v", err)
	}
	mp3 := r.mtoonParts[&b1.Drawables[0].Parts[0]]
	if mp3 == nil || !mp3.group.Valid() || !mp3.uniform.Valid() || !mp3.maps.tex.Valid() {
		t.Fatal("re-Added mtoon part missing valid GPU resources")
	}
	enc := sr.Device().BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("re-Add draw error: %v", err)
	}
	px := sr.Image().RGBAAt(16, 16)
	if px.B < 200 || px.G < 100 {
		t.Errorf("re-Add MToon rendered pixel = %+v, want blue shade + green matcap", px)
	}
	r.Remove(h3)
	if r.residentBufferBytes != 0 || r.residentTextureBytes != whiteBytes {
		t.Fatalf("after final Remove: resident bytes = (buf=%d, tex=%d), want (0, %d)",
			r.residentBufferBytes, r.residentTextureBytes, whiteBytes)
	}
}
