package render3d

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
)

func TestNodeMaterialSetTextureRejectsInvalidDescriptors(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	g := NewShaderGraph("tex-desc-check", ShaderOutputUnlit)
	g.AddParam(ShaderParam{Name: "tex", Type: SocketTexture2D})
	g.AddNode(ShaderNode{ID: "pt", Kind: NodeParam, Param: "tex"})
	g.AddNode(ShaderNode{ID: "st", Kind: NodeSampleTexture2D})
	g.AddNode(ShaderNode{ID: "out", Kind: NodeOutputUnlit})
	g.Connect("pt", "out", "st", "texture").Connect("st", "rgb", "out", "color")

	mat, err := NewNodeMaterial(nil, dev, g, NodeMaterialOptions{
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewNodeMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })

	cases := []struct {
		name string
		desc gpu.TextureDesc
	}{
		{
			name: "cubemap",
			desc: gpu.TextureDesc{Label: "cube", Width: 4, Height: 4, Dimension: gpu.DimCube, Layers: 6, Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled},
		},
		{
			name: "2d-array",
			desc: gpu.TextureDesc{Label: "array", Width: 4, Height: 4, Dimension: gpu.Dim2DArray, Layers: 2, Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled},
		},
		{
			name: "msaa",
			desc: gpu.TextureDesc{Label: "msaa", Width: 4, Height: 4, Dimension: gpu.Dim2D, SampleCount: 4, Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled | gpu.TextureRenderAttachment},
		},
		{
			name: "non-sampled",
			desc: gpu.TextureDesc{Label: "nonsampled", Width: 4, Height: 4, Dimension: gpu.Dim2D, Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureRenderAttachment},
		},
		{
			name: "depth",
			desc: gpu.TextureDesc{Label: "depth", Width: 4, Height: 4, Dimension: gpu.Dim2D, Format: gpu.FormatDepth24Plus, Usage: gpu.TextureSampled | gpu.TextureRenderAttachment},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := dev.CreateTexture(nil, tc.desc)
			if err != nil {
				t.Fatalf("CreateTexture(%s): %v", tc.name, err)
			}
			t.Cleanup(func() { _ = raw.Close() })
			wrapped := &GPUTexture{
				tex:    raw,
				width:  tc.desc.Width,
				height: tc.desc.Height,
			}
			err = mat.SetTexture("tex", wrapped)
			if !errors.Is(err, ErrInvalidTexture) || !errors.Is(err, ErrInvalidShaderGraph) {
				t.Fatalf("SetTexture(%s) = %v, want ErrInvalidTexture & ErrInvalidShaderGraph", tc.name, err)
			}
		})
	}
}
