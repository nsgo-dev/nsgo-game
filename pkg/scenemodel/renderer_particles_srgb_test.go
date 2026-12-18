package scenemodel

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestRendererParticlesMaterialTextureStaysSRGBInLinearOutput(t *testing.T) {
	tex := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	tex.SetNRGBA(0, 0, color.NRGBA{R: 128, G: 96, B: 64, A: 255})
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, tex); err != nil {
		t.Fatalf("encode texture: %v", err)
	}
	fsys := fstest.MapFS{
		"materials/particle.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Particle\ntexture: textures/particle.png\n")},
		"textures/particle.png":            {Data: pngData.Bytes()},
		"fx/particle.particles3d.yaml":     {Data: []byte("version: 1\nblend: alpha\nmaxParticles: 1\nlifetimeMin: 1s\nlifetimeMax: 1s\n")},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
			ID: "particles", Material: "materials/particle.material.yaml",
			Particles3D: &sceneformat.Particles3DRef{File: "fx/particle.particles3d.yaml"},
		}}}},
	}
	for _, linear := range []bool{false, true} {
		t.Run(fmt.Sprintf("linear_%v", linear), func(t *testing.T) {
			built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fsys))
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{ColorFormat: gpu.FormatRGBA16Float, DepthFormat: gpu.FormatDepth24Plus, LinearOutput: linear})
			if err != nil {
				t.Fatalf("NewRenderer: %v", err)
			}
			t.Cleanup(func() { _ = r.Close() })
			if len(r.handles) == 0 || len(r.handles[0].emitters) != 1 {
				t.Fatalf("particle GPU resources = %#v, want one emitter", r.handles)
			}
			texGPU := r.handles[0].emitters[0].tex
			if texGPU == nil {
				t.Fatal("particle material texture was not uploaded")
			}
			if !texGPU.SRGB() {
				t.Fatalf("particle material texture format = %v, want sRGB", texGPU.Format())
			}
		})
	}
}
