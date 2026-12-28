package scenemodel

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestUnpackAheadServesAnyOrder takes the pictures in and against the order they are decoded in: every picture arrives, no more than unpackWorkers are held, and nothing waits forever.
func TestUnpackAheadServesAnyOrder(t *testing.T) {
	var specs []unpackSpec
	for i := range 12 {
		img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
		for p := range 16 {
			img.SetNRGBA(p%4, p/4, color.NRGBA{R: uint8(i), A: 255})
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		packed, err := render3d.NewEncodedImage(buf.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		specs = append(specs, unpackSpec{tex: &Texture{Image: packed, Mipmaps: true}, srgb: i%2 == 0})
	}
	backwards := slices.Clone(specs)
	slices.Reverse(backwards)
	for name, order := range map[string][]unpackSpec{"in order": specs, "backwards": backwards, "only some": specs[5:7]} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				u := newUnpackAhead(specs)
				ahead := 0
				for _, sp := range order {
					synctest.Wait()
					if n := len(u.slots); n > unpackWorkers {
						t.Fatalf("%d pictures are held decoded, want at most %d", n, unpackWorkers)
					}
					res, ok, err := u.take(sp.tex, sp.srgb, sp.coverage)
					if err != nil {
						t.Fatal(err)
					}
					if !ok {
						continue // the renderer decodes this one itself
					}
					ahead++
					want := slices.IndexFunc(specs, func(x unpackSpec) bool { return x.tex == sp.tex })
					if int(res.buf.Pixels[0]) != want {
						t.Errorf("picture %d came for %d", res.buf.Pixels[0], want)
					}
					if len(res.mips) != 3 {
						t.Errorf("precomputed mip levels = %d, want 3 for 4x4", len(res.mips))
					}
				}
				if name == "in order" && ahead != len(specs) {
					t.Errorf("%d of %d pictures were ready", ahead, len(specs))
				}
				u.stop()
			})
		})
	}
}

// TestUnpackAheadPreMippedMatchesSync verifies that packed mipmapped textures
// pre-mipped off the UI thread produce byte-identical rendered frames to
// synchronous UploadTexture (for both sRGB and linear, even and odd sizes).
func TestUnpackAheadPreMippedMatchesSync(t *testing.T) {
	for _, tc := range []struct {
		name string
		w, h int
		srgb bool
	}{
		{"pot_srgb", 16, 16, true},
		{"pot_linear", 16, 16, false},
		{"npot_srgb", 13, 9, true},
		{"npot_linear", 13, 9, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img := image.NewNRGBA(image.Rect(0, 0, tc.w, tc.h))
			for y := range tc.h {
				for x := range tc.w {
					img.SetNRGBA(x, y, color.NRGBA{
						R: uint8((x*29 + y*13) & 0xff),
						G: uint8((x*7 + y*41) & 0xff),
						B: uint8(((x ^ y) * 19) & 0xff),
						A: uint8(128 + ((x + y) & 0x7f)),
					})
				}
			}
			var pngBuf bytes.Buffer
			if err := png.Encode(&pngBuf, img); err != nil {
				t.Fatal(err)
			}
			encImg, err := render3d.NewEncodedImage(pngBuf.Bytes())
			if err != nil {
				t.Fatal(err)
			}

			makeScene := func(src image.Image) *Built {
				root := scene3d.NewNode("root")
				card := scene3d.NewNode("card")
				root.AddChild(card)
				mat := Material{
					BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
					Unlit:     true,
				}
				tex := &Texture{
					Name:    "t",
					Image:   src,
					Mipmaps: true,
					Sampler: render3d.SamplerLinearRepeat(),
				}
				if tc.srgb {
					mat.BaseColorTexture = tex
				} else {
					// Put in MetallicRoughness (linear) on a lit surface so linear mips are sampled.
					mat.Unlit = false
					mat.Metallic = 1
					mat.Roughness = 1
					mat.MetallicRoughnessTexture = tex
				}
				return &Built{
					Nodes3D: sceneformat.Nodes3D{
						Layers:  map[string]*scene3d.Node{"default": root},
						Objects: map[string]*scene3d.Node{"card": card},
					},
					Drawables: []*Drawable{{
						Object: "card",
						Node:   card,
						Parts: []Part{{
							Mesh: render3d.Mesh{
								Positions: []math3d.Vec3{{X: -1, Y: -1, Z: 0}, {X: 1, Y: -1, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: -1, Y: 1, Z: 0}},
								Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
								UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 4, Y: 0}, {X: 4, Y: 4}, {X: 0, Y: 4}},
								Indices:   []uint32{0, 1, 2, 0, 2, 3},
							},
							Material: mat,
						}},
					}},
				}
			}

			render := func(b *Built) []byte {
				sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
				defer sr.Close()
				r, err := NewRenderer(nil, sr.Device(), b, RendererOptions{
					ColorFormat: gpu.FormatRGBA8Unorm,
					DepthFormat: gpu.FormatDepth24Plus,
				})
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = r.Close() }()
				r.SetViewport(32, 32)
				// Far enough to sample higher mip levels (mip 1..3).
				cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 8}, math3d.DegToRad(45), 1, 0.1, 50)
				cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
				if _, err := r.PrepareScene(cam); err != nil {
					t.Fatal(err)
				}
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
					t.Fatal(err)
				}
				return slices.Clone(sr.Image().Pix)
			}

			want := render(makeScene(img))
			got := render(makeScene(encImg))
			if !bytes.Equal(want, got) {
				t.Fatalf("%s: pre-mipped packed texture rendered differently from sync UploadTexture", tc.name)
			}
		})
	}
}
