package scenemodel

import (
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// drawBlendTestScene builds a scene of one box per material body in mats, draws it once on a 32 by 32 software GPU and returns the renderer.
func drawBlendTestScene(t *testing.T, mats ...string) *Renderer {
	t.Helper()
	fsys := fstest.MapFS{}
	objs := ""
	for i, body := range mats {
		name := string(rune('a' + i))
		fsys["materials/"+name+".material.yaml"] = &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: " + name + "\n" + body)}
		objs += "      - id: " + name + "\n        mesh: box\n        material: materials/" + name + ".material.yaml\n"
	}
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: level\n    objects:\n" + objs))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := Build(doc, scene3d.NewNode("root"), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := NewRenderer(nil, dev, built, RendererOptions{Label: "blend"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(45), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	if _, err := r.Prepare(cam, render3d.LightRig{}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	return r
}

// TestMaterialBlendVariantsAreMadeOnDemand checks that a scene without blend modes makes no blend pipeline variant, and that one with an additive and a screen part makes one each, reused across parts and frames.
func TestMaterialBlendVariantsAreMadeOnDemand(t *testing.T) {
	if r := drawBlendTestScene(t, "baseColor: \"#808080\"\n", "baseColor: \"#808080\"\nopacity: 0.5\n", "baseColor: \"#808080\"\nblend: overlay\n"); len(r.blendPipes) != 0 {
		t.Errorf("a scene without 3D blend modes made %d blend pipelines, want 0", len(r.blendPipes))
	}
	r := drawBlendTestScene(t, "blend: lighter\n", "blend: lighter\nopacity: 0.5\n", "blend: screen\n")
	if len(r.blendPipes) != 2 {
		t.Fatalf("made %d blend pipelines, want 2 (add and screen)", len(r.blendPipes))
	}
	for key, p := range r.blendPipes {
		desc, ok := r.blendDescs[key.base]
		if !ok {
			t.Fatalf("%v variant of a pipeline createPartPipeline did not record", key.blend)
		}
		if desc.Targets[0].Blend == nil || *desc.Targets[0].Blend != *gpu.BlendAlpha() {
			t.Errorf("%v variant made from a pipeline blending with %v, want alpha blending", key.blend, desc.Targets[0].Blend)
		}
		if got := r.blendPipeline(key.base, key.blend); got != p {
			t.Errorf("%v variant was made again", key.blend)
		}
	}
	if opaque := r.pipes[ShadingLit][0]; r.blendPipeline(opaque, MaterialBlendAdd) != opaque {
		t.Error("blendPipeline made an additive variant of an opaque pipeline")
	}
}

func TestCustomShaderDescUsesMaterialBlend(t *testing.T) {
	cs := &CustomShader{Language: render3d.ShaderWGSL, Source: internalWGSLShader}
	for _, tc := range []struct {
		m    Material
		want *gpu.BlendState
	}{
		{Material{AlphaMode: render3d.AlphaOpaque, Shader: cs}, gpu.BlendOpaque()},
		{Material{AlphaMode: render3d.AlphaBlend, Shader: cs}, gpu.BlendAlpha()},
		{Material{AlphaMode: render3d.AlphaBlend, Blend: MaterialBlendAdd, Shader: cs}, gpu.BlendAdditive()},
		{Material{AlphaMode: render3d.AlphaBlend, Blend: MaterialBlendMultiply, Shader: cs}, gpu.BlendMultiply()},
		{Material{AlphaMode: render3d.AlphaOpaque, Blend: MaterialBlendAdd, Shader: cs}, gpu.BlendOpaque()},
	} {
		desc := customShaderDescFromMaterial("custom", &tc.m, nil, nil, gpu.FrontCCW, gpu.FormatUndefined, gpu.FormatDepth24Plus, 1, false)
		if *desc.Blend != *tc.want {
			t.Errorf("AlphaMode %v Blend %v: blend state %+v, want %+v", tc.m.AlphaMode, tc.m.Blend, *desc.Blend, *tc.want)
		}
	}
	normal := Material{AlphaMode: render3d.AlphaBlend, Shader: cs}
	add := normal
	add.Blend = MaterialBlendAdd
	if customShaderKeyHash(&normal) == customShaderKeyHash(&add) {
		t.Error("an additive custom shader material shares the alpha-blended one's key")
	}
}
