package render3d

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// cutoutTestCard returns a 2x2 quad on y = 0 facing +Y whose U runs along +X and V along +Z, with every vertex colored white at alpha colorAlpha.
func cutoutTestCard(colorAlpha float32) ColoredMesh {
	up := math3d.Vec3Up()
	c := math3d.Vec4{X: 1, Y: 1, Z: 1, W: colorAlpha}
	return ColoredMesh{
		Positions: []math3d.Vec3{{X: -1, Z: -1}, {X: 1, Z: -1}, {X: 1, Z: 1}, {X: -1, Z: 1}},
		Normals:   []math3d.Vec3{up, up, up, up},
		UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
		Colors:    []math3d.Vec4{c, c, c, c},
		Indices:   []uint32{0, 2, 1, 0, 3, 2},
	}
}

// cutoutTarget is one shadow map type under test: record opens its passes and calls draw in each, depth reads its depth texture back, and pipes counts its cutout pipelines.
type cutoutTarget struct {
	name   string
	record func(enc *gpu.Encoder, draw func(opaque func(*GPUMesh) bool, cutout func(ShadowCutoutMesh, ShadowCutout) bool))
	depth  func() []float32
	pipes  func() int
}

func cutoutReadDepth(t *testing.T, dev *gpu.Device, tex *gpu.Texture) []float32 {
	t.Helper()
	d := tex.Desc()
	var raw []byte
	dev.ReadTexture(tex, gpu.TextureRegion{Width: d.Width, Height: d.Height}, func(b []byte, err error) {
		if err != nil {
			t.Fatalf("ReadTexture: %v", err)
		}
		raw = append([]byte(nil), b...)
	})
	return DecodeDepth32Float(raw)
}

func cutoutWritten(depth []float32) int {
	n := 0
	for _, d := range depth {
		if d < 1 {
			n++
		}
	}
	return n
}

// TestShadowCutoutCasters draws #3800's half-transparent card into every shadow map type, once opaque with DrawCaster and then as cutout casters with DrawCutoutCaster, and counts the depth texels each writes: the cutout half-transparent card writes half of the opaque card's, an alpha-hashed card at alpha 0.5 about half and the same texels every time, a card cut by its vertex alpha none, and an opaque one all of them. Only cutout casters create the cutout pipelines.
func TestShadowCutoutCasters(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cardMesh := cutoutTestCard(1)
	card, err := UploadMesh(nil, dev, Mesh{Positions: cardMesh.Positions, Normals: cardMesh.Normals, UVs: cardMesh.UVs, Indices: cardMesh.Indices}, MeshUpload{})
	if err != nil {
		t.Fatal(err)
	}
	clearCard, err := UploadColoredMesh(nil, dev, cutoutTestCard(0.25), MeshUpload{})
	if err != nil {
		t.Fatal(err)
	}
	solidCard, err := UploadColoredMesh(nil, dev, cutoutTestCard(1), MeshUpload{})
	if err != nil {
		t.Fatal(err)
	}
	pixels := make([]byte, 8*8*4)
	for i := range 64 {
		copy(pixels[i*4:], []byte{128, 128, 128, 0})
		if i%8 < 4 {
			pixels[i*4+3] = 255
		}
	}
	half, err := UploadTexturePixels(nil, dev, PixelBuffer{Width: 8, Height: 8, Format: gpu.FormatRGBA8Unorm, Pixels: pixels}, TextureUpload{})
	if err != nil {
		t.Fatal(err)
	}
	nearest, err := NewGPUSampler(nil, dev, SamplerNearestClamp())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = card.Close()
		_ = clearCard.Close()
		_ = solidCard.Close()
		_ = half.Close()
		_ = nearest.Close()
	})

	// The directional and cascaded lights shine straight down on the card 1 m above the origin; the spot and point lights sit at the origin under the card 2 m above them.
	dirModel := math3d.Translate(math3d.Vec3{Y: 1})
	localModel := math3d.Translate(math3d.Vec3{Y: 2})

	dir, err := NewDirectionalShadowMap(nil, dev, ShadowMapOptions{Resolution: 64, CullMode: gpu.CullBack})
	if err != nil {
		t.Fatal(err)
	}
	dirCfg := DefaultDirectionalShadowConfig()
	dirCfg.Direction = math3d.Vec3{Y: -1}
	dirCfg.OrthoSize = 4
	dirCfg.Resolution = 64
	if _, err := dir.Update(dev, dirCfg); err != nil {
		t.Fatal(err)
	}

	csmCfg := DefaultCSMConfig()
	csmCfg.Resolution = 64
	csm, err := NewCascadedShadowMap(nil, dev, csmCfg)
	if err != nil {
		t.Fatal(err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 5}, math3d.DegToRad(60), 1, 0.5, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	frame := FitCascadesFromCamera(cam, math3d.Vec3{Y: -1}, csm.Config())

	spotLight := SpotLight{Direction: math3d.Vec3{Y: 1}, Range: 10, Intensity: 1, OuterConeAngle: math3d.DegToRad(60)}
	spot, err := NewSpotShadowMap(nil, dev, SpotShadowConfig{Resolution: 64})
	if err != nil {
		t.Fatal(err)
	}
	if err := spot.Update(dev, spotLight); err != nil {
		t.Fatal(err)
	}
	atlas, err := NewSpotShadowAtlas(nil, dev, SpotShadowConfig{Resolution: 32})
	if err != nil {
		t.Fatal(err)
	}
	if err := atlas.Update(dev, []SpotLight{spotLight}); err != nil {
		t.Fatal(err)
	}
	point, err := NewPointShadowMap(nil, dev, PointShadowConfig{FaceResolution: 32})
	if err != nil {
		t.Fatal(err)
	}
	if err := point.Update(dev, PointLight{Range: 10, Intensity: 1}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = dir.Close()
		_ = csm.Close()
		_ = spot.Close()
		_ = atlas.Close()
		_ = point.Close()
	})

	targets := []cutoutTarget{
		{
			name: "directional",
			record: func(enc *gpu.Encoder, draw func(func(*GPUMesh) bool, func(ShadowCutoutMesh, ShadowCutout) bool)) {
				pass := dir.BeginShadowPass(dev, enc)
				draw(func(m *GPUMesh) bool { return dir.DrawCasterWithMode(pass, m, dirModel, ShadowDoubleSided) },
					func(m ShadowCutoutMesh, c ShadowCutout) bool {
						return dir.DrawCutoutCaster(pass, m, dirModel, ShadowDoubleSided, false, c)
					})
				pass.End()
			},
			depth: func() []float32 { return cutoutReadDepth(t, dev, dir.DepthTexture()) },
			pipes: func() int { return dir.cutout.pipelineCount() },
		},
		{
			name: "cascades",
			record: func(enc *gpu.Encoder, draw func(func(*GPUMesh) bool, func(ShadowCutoutMesh, ShadowCutout) bool)) {
				if err := csm.Update(dev, frame); err != nil {
					t.Fatal(err)
				}
				for i := range csm.CascadeCount() {
					pass := csm.BeginCascadePass(enc, i)
					draw(func(m *GPUMesh) bool { return csm.DrawCaster(pass, m, dirModel) },
						func(m ShadowCutoutMesh, c ShadowCutout) bool { return csm.DrawCutoutCaster(pass, m, dirModel, c) })
					pass.End()
				}
			},
			depth: func() []float32 { return cutoutReadDepth(t, dev, csm.DepthTexture()) },
			pipes: func() int { return csm.cutout.pipelineCount() },
		},
		{
			name: "spot",
			record: func(enc *gpu.Encoder, draw func(func(*GPUMesh) bool, func(ShadowCutoutMesh, ShadowCutout) bool)) {
				pass := spot.BeginShadowPass(dev, enc)
				draw(func(m *GPUMesh) bool { return spot.DrawCasterWithMode(pass, m, localModel, ShadowDoubleSided) },
					func(m ShadowCutoutMesh, c ShadowCutout) bool {
						return spot.DrawCutoutCaster(pass, m, localModel, ShadowDoubleSided, false, c)
					})
				pass.End()
			},
			depth: func() []float32 { return cutoutReadDepth(t, dev, spot.DepthTexture()) },
			pipes: func() int { return spot.res.cutout.pipelineCount() },
		},
		{
			name: "spot atlas",
			record: func(enc *gpu.Encoder, draw func(func(*GPUMesh) bool, func(ShadowCutoutMesh, ShadowCutout) bool)) {
				pass := atlas.BeginTilePass(dev, enc, 0)
				draw(func(m *GPUMesh) bool { return atlas.DrawCasterWithMode(pass, m, localModel, ShadowDoubleSided) },
					func(m ShadowCutoutMesh, c ShadowCutout) bool {
						return atlas.DrawCutoutCaster(pass, m, localModel, ShadowDoubleSided, false, c)
					})
				pass.End()
			},
			depth: func() []float32 { return cutoutReadDepth(t, dev, atlas.DepthTexture()) },
			pipes: func() int { return atlas.res.cutout.pipelineCount() },
		},
		{
			name: "point",
			record: func(enc *gpu.Encoder, draw func(func(*GPUMesh) bool, func(ShadowCutoutMesh, ShadowCutout) bool)) {
				for face := range gpu.CubeFace(PointShadowFaceCount) {
					pass := point.BeginFacePass(dev, enc, face)
					draw(func(m *GPUMesh) bool { return point.DrawCasterWithMode(pass, m, localModel, ShadowDoubleSided) },
						func(m ShadowCutoutMesh, c ShadowCutout) bool {
							return point.DrawCutoutCaster(pass, m, localModel, ShadowDoubleSided, false, c)
						})
					pass.End()
				}
			},
			depth: func() []float32 { return cutoutReadDepth(t, dev, point.DepthTexture()) },
			pipes: func() int { return point.res.cutout.pipelineCount() },
		},
	}

	for _, tg := range targets {
		t.Run(tg.name, func(t *testing.T) {
			render := func(drawOne func(opaque func(*GPUMesh) bool, cutout func(ShadowCutoutMesh, ShadowCutout) bool) bool) []float32 {
				t.Helper()
				enc := dev.BeginEncoder()
				tg.record(enc, func(opaque func(*GPUMesh) bool, cutout func(ShadowCutoutMesh, ShadowCutout) bool) {
					if !drawOne(opaque, cutout) {
						t.Fatal("caster refused")
					}
				})
				dev.Submit(enc.Finish())
				sr.WaitIdle()
				if err := sr.LastError(); err != nil {
					t.Fatalf("software renderer: %v", err)
				}
				return tg.depth()
			}
			opaque := cutoutWritten(render(func(o func(*GPUMesh) bool, _ func(ShadowCutoutMesh, ShadowCutout) bool) bool { return o(card) }))
			if opaque < 100 {
				t.Fatalf("opaque card wrote %d depth texels, want at least 100", opaque)
			}
			if n := tg.pipes(); n != 0 {
				t.Fatalf("opaque caster created %d cutout pipelines, want 0", n)
			}
			cutoutCount := func(mesh ShadowCutoutMesh, cut ShadowCutout) (int, []float32) {
				d := render(func(_ func(*GPUMesh) bool, c func(ShadowCutoutMesh, ShadowCutout) bool) bool { return c(mesh, cut) })
				return cutoutWritten(d), d
			}
			halfCut := ShadowCutout{Texture: half, Sampler: nearest, Alpha: 1, Cutoff: 0.5}
			halfN, _ := cutoutCount(card, halfCut)
			hashCut := ShadowCutout{Alpha: 0.5, Hash: true}
			hashN, hashDepth := cutoutCount(card, hashCut)
			hashN2, hashDepth2 := cutoutCount(card, hashCut)
			clearN, _ := cutoutCount(clearCard, ShadowCutout{Alpha: 1, Cutoff: 0.5})
			solidN, _ := cutoutCount(solidCard, ShadowCutout{Alpha: 1, Cutoff: 0.5})
			t.Logf("depth texels written: opaque %d, half-transparent cutout %d, alpha hash 0.5 %d, vertex alpha 0.25 %d, vertex alpha 1 %d", opaque, halfN, hashN, clearN, solidN)
			if r := float64(halfN) / float64(opaque); !(math.Abs(r-0.5) <= 0.06) {
				t.Errorf("half-transparent cutout wrote %d of the opaque card's %d texels (%.3f), want half", halfN, opaque, r)
			}
			if r := float64(hashN) / float64(opaque); !(math.Abs(r-0.5) <= 0.1) {
				t.Errorf("alpha hash 0.5 wrote %d of the opaque card's %d texels (%.3f), want about half", hashN, opaque, r)
			}
			if hashN != hashN2 || !slices.Equal(hashDepth, hashDepth2) {
				t.Error("alpha hash wrote different texels on a second draw")
			}
			if clearN != 0 {
				t.Errorf("card with vertex alpha 0.25 under cutoff 0.5 wrote %d texels, want 0", clearN)
			}
			if solidN != opaque {
				t.Errorf("card with vertex alpha 1 wrote %d texels, the opaque card %d", solidN, opaque)
			}
			if n := tg.pipes(); n != 2 {
				t.Errorf("cutout casters created %d pipelines, want 2 (plain and colored vertices)", n)
			}
			// Opaque casters after cutout ones go back to the vertex-only pipeline.
			mixed := cutoutWritten(render(func(o func(*GPUMesh) bool, c func(ShadowCutoutMesh, ShadowCutout) bool) bool {
				return c(card, halfCut) && o(card)
			}))
			if mixed != opaque {
				t.Errorf("opaque card drawn after a cutout one wrote %d texels, want %d", mixed, opaque)
			}
		})
	}
}
