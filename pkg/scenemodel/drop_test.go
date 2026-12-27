package scenemodel_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"io"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestDropUploadedData checks that a renderer draws the same picture after the vertex data and the pictures of its scene are freed, and that everything that would need them again says so.
func TestDropUploadedData(t *testing.T) {
	built := makeEncodedTextureBuilt(t,
		&scenemodel.Texture{Name: "albedo", Image: checker(16), Sampler: render3d.SamplerLinearRepeat()}, nil,
		&scenemodel.Texture{Name: "normal", Image: solid(8, color.NRGBA{R: 160, G: 128, B: 230, A: 255}), Sampler: render3d.SamplerLinearRepeat()})
	part := &built.Drawables[0].Parts[0]
	for _, p := range part.Mesh.Positions {
		part.Mesh.Tangents = append(part.Mesh.Tangents, math3d.Vec4{X: 1, W: 1})
		part.VertexColors = append(part.VertexColors, math3d.Vec4{X: .5 + p.X, Y: .5 + p.Y, Z: .5 + p.Z, W: 1})
	}
	sr := gpu.NewSoftwareRenderer(96, 96, gpu.FormatDepth24Plus)
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1.4, Y: 1.2, Z: 1.8}, .8, 1, .1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	draw := func() []byte {
		t.Helper()
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatal(err)
		}
		enc := sr.Device().BeginEncoder()
		r.RecordShadows(enc)
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatal(err)
		}
		return slices.Clone(sr.Image().Pix)
	}
	before, positions := draw(), part.Mesh.Positions
	built.DropUploadedData()
	built.DropUploadedData() // changes nothing more
	if after := draw(); !bytes.Equal(before, after) {
		t.Error("the scene draws another picture once its data is dropped")
	}
	if m := part.Mesh; len(m.Normals)+len(m.UVs)+len(m.Tangents)+len(part.VertexColors) != 0 || !slices.Equal(m.Positions, positions) || len(m.Indices) == 0 {
		t.Errorf("the part keeps %d normals, %d UVs, %d tangents, %d colors, %d positions and %d indices", len(m.Normals), len(m.UVs), len(m.Tangents), len(part.VertexColors), len(m.Positions), len(m.Indices))
	}
	if img := part.Material.BaseColorTexture.Image; img.Bounds().Dx() != 16 {
		t.Errorf("the dropped picture is %v", img.Bounds())
	} else if _, err := render3d.PixelBufferFromImage(img); !errors.Is(err, render3d.ErrImageDropped) {
		t.Errorf("an upload of the dropped picture returned %v", err)
	}
	if err := scenemodel.ExportGLB(built, io.Discard, scenemodel.ExportOptions{}); !errors.Is(err, scenemodel.ErrDataDropped) {
		t.Errorf("ExportGLB returned %v", err)
	}
	if err := scenemodel.ExportUSDZ(built, io.Discard, scenemodel.USDZExportOptions{}); !errors.Is(err, scenemodel.ErrDataDropped) {
		t.Errorf("ExportUSDZ returned %v", err)
	}
	if again, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus}); !errors.Is(err, scenemodel.ErrDataDropped) {
		t.Errorf("a second NewRenderer returned %v", err)
		if again != nil {
			_ = again.Close()
		}
	}
}

// TestBuildAfterDropUploadedData checks that assets load a model again after a scene made from them dropped its data, and that the document keeps all but the geometry.
func TestBuildAfterDropUploadedData(t *testing.T) {
	jpg := encodeEncodedTextureTestJPEG(t, 16, 16, color.RGBA{R: 210, G: 80, B: 40, A: 255})
	glb := exportBytes(t, makeEncodedTextureBuilt(t,
		&scenemodel.Texture{Name: "albedo", Encoded: &scenemodel.EncodedImage{Bytes: jpg, MimeType: "image/jpeg"}, Sampler: render3d.SamplerLinearRepeat()}, nil, nil,
	), scenemodel.ExportOptions{})
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "prop", Model: "models/prop.glb"}}}}}
	files := fstest.MapFS{"models/prop.glb": {Data: glb}}
	for name, assets := range map[string]*scenemodel.Assets{"decoded": scenemodel.NewAssets(files), "packed": scenemodel.NewAssets(files).KeepImagesPacked()} {
		build := func() *scenemodel.Built {
			t.Helper()
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
			if err != nil {
				t.Fatal(err)
			}
			return built
		}
		first := build()
		want := exportBytes(t, first, scenemodel.ExportOptions{})
		var full *gltf.Document
		for _, m := range first.Models {
			full = m.Doc
		}
		first.DropUploadedData()
		for _, m := range first.Models {
			if m.Doc == full || len(m.Doc.Buffers) != 0 || len(m.Doc.Nodes) != len(full.Nodes) || len(m.Doc.Meshes) != len(full.Meshes) || len(full.Buffers) == 0 {
				t.Errorf("%s: the scene keeps a document with %d buffers, %d nodes and %d meshes", name, len(m.Doc.Buffers), len(m.Doc.Nodes), len(m.Doc.Meshes))
			}
		}
		if got := exportBytes(t, build(), scenemodel.ExportOptions{}); !bytes.Equal(got, want) {
			t.Errorf("%s: the scene built again is another one", name)
		}
	}
}

func checker(n int) *image.NRGBA {
	img := solid(n, color.NRGBA{R: 230, G: 90, B: 40, A: 255})
	for y := range n {
		for x := range n {
			if (x/4+y/4)%2 == 0 {
				img.SetNRGBA(x, y, color.NRGBA{R: 40, G: 90, B: 230, A: 255})
			}
		}
	}
	return img
}

func solid(n int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	for i := range n * n {
		img.SetNRGBA(i%n, i/n, c)
	}
	return img
}
