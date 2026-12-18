package scenemodel_test

import (
	"bytes"
	"image"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const reproLensSceneYAML = `version: 4
environment:
  tonemapping: aces
  lens:
    distortion: { k1: 0.1 }
    chromaticAberration: 0.005
    grain: { strength: 0.08, seed: 1 }
layers:
  - name: world
    objects:
      - id: sun
        rotX: -45
        rotY: 30
        light:
          kind: directional
          intensity: 3
      - id: cam
        posZ: 6
        y: 1
        camera:
          fov: 50
      - id: cube
        mesh: box
`

func renderBuiltWithRenderer(t *testing.T, built *scenemodel.Built, w, h int) *image.RGBA {
	t.Helper()
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(float32(w), float32(h))
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: r.ClearColor(core.RGB(0x000000)),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1,
		},
	})
	r.DrawSky(pass)
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

func TestEnvironmentLensReproSceneGoldenRender(t *testing.T) {
	const w, h = 96, 64
	doc, err := sceneformat.Parse([]byte(reproLensSceneYAML))
	if err != nil {
		t.Fatalf("Parse repro scene: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !built.Environment.HasLens {
		t.Fatal("Environment.HasLens = false, want true")
	}
	chain, uniforms := built.Environment.LensChain(0)
	if chain == nil {
		t.Fatal("Environment.LensChain(0) returned nil chain")
	}
	if chain.Len() != 3 || len(uniforms) != 3 {
		t.Fatalf("chain.Len()=%d uniforms=%d, want 3 (distortion, chromatic aberration, grain)", chain.Len(), len(uniforms))
	}
	if !chain.HasUniform(0, "K1") || !chain.HasUniform(1, "Amount") || !chain.HasUniform(2, "Seed") {
		t.Fatal("LensChain effect order mismatch: want distortion, chromatic aberration, grain")
	}

	raw := renderBuiltWithRenderer(t, built, w, h)
	got, err := chain.Reference(raw, w, h, uniforms)
	if err != nil {
		t.Fatalf("Chain.Reference: %v", err)
	}
	if bytes.Equal(got.Pix, raw.Pix) {
		t.Fatal("LensChain did not modify the rendered repro scene")
	}
	assertReference(t, gametest.GoldenPath("", "lens_repro"), got)

	// Calling LensChain with frame 1 reuses the compiled chain pointer and advances the grain deterministically.
	chain1, uniforms1 := built.Environment.LensChain(1)
	if chain1 != chain {
		t.Fatal("LensChain(1) recompiled the chain instead of reusing the cached chain")
	}
	frame1, err := chain1.Reference(raw, w, h, uniforms1)
	if err != nil {
		t.Fatalf("Chain.Reference frame 1: %v", err)
	}
	if bytes.Equal(frame1.Pix, got.Pix) {
		t.Fatal("LensChain(1) produced the same grain as frame 0")
	}
	frame1Again, err := chain1.Reference(raw, w, h, uniforms1)
	if err != nil {
		t.Fatalf("Chain.Reference frame 1 repeat: %v", err)
	}
	if !bytes.Equal(frame1.Pix, frame1Again.Pix) {
		t.Fatal("LensChain(1) was not deterministic across repeated runs")
	}
}

func TestEnvironmentWithoutLensReturnsNilChainAndRendersUnchanged(t *testing.T) {
	const w, h = 96, 64
	docWithLens, err := sceneformat.Parse([]byte(reproLensSceneYAML))
	if err != nil {
		t.Fatalf("Parse repro scene: %v", err)
	}
	docPlain := docWithLens.Clone()
	docPlain.Environment.Lens = nil

	builtPlain, err := scenemodel.Build(docPlain, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build plain: %v", err)
	}
	if builtPlain.Environment.HasLens {
		t.Fatal("plain scene Environment.HasLens = true, want false")
	}
	if chain, uniforms := builtPlain.Environment.LensChain(0); chain != nil || uniforms != nil {
		t.Fatalf("plain scene LensChain = (%v, %v), want (nil, nil)", chain, uniforms)
	}

	// Renderer output itself is unaffected by environment.lens because the caller applies LensChain.
	builtWithLens, err := scenemodel.Build(docWithLens, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build with lens: %v", err)
	}
	imgPlain := renderBuiltWithRenderer(t, builtPlain, w, h)
	imgWithLensRaw := renderBuiltWithRenderer(t, builtWithLens, w, h)
	if !bytes.Equal(imgPlain.Pix, imgWithLensRaw.Pix) {
		t.Fatal("scene without lens did not render identically to the raw renderer output")
	}

	// An empty or all-zero lens block also returns a nil chain.
	docZero := docPlain.Clone()
	docZero.Environment.Lens = &sceneformat.LensDoc{
		Distortion: &sceneformat.LensDistortionDoc{K1: 0, K2: 0, Scale: sceneformat.Float32(1)},
		Vignette:   &sceneformat.LensVignetteDoc{Strength: 0},
		Grain:      &sceneformat.FilmGrainDoc{Strength: 0},
	}
	builtZero, err := scenemodel.Build(docZero, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build zero lens: %v", err)
	}
	if chain, uniforms := builtZero.Environment.LensChain(0); chain != nil || uniforms != nil {
		t.Fatalf("all-zero lens block LensChain = (%v, %v), want (nil, nil)", chain, uniforms)
	}
}

func TestEnvironmentLensAllFourEffectsFixedOrder(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Environment: &sceneformat.EnvironmentDoc{
			Lens: &sceneformat.LensDoc{
				Distortion:          &sceneformat.LensDistortionDoc{K1: 0.08, K2: 0.02, Scale: sceneformat.Float32(0.94)},
				ChromaticAberration: 0.004,
				Vignette:            &sceneformat.LensVignetteDoc{Strength: 0.5, Radius: sceneformat.Float32(0.55), Softness: sceneformat.Float32(0.4), Color: "#100820"},
				Grain:               &sceneformat.FilmGrainDoc{Strength: 0.06, Size: sceneformat.Float32(1.5), Seed: 7},
			},
		},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	chain, u := built.Environment.LensChain(4)
	if chain == nil || chain.Len() != 4 || len(u) != 4 {
		t.Fatalf("chain=%v len=%d uniforms=%d, want 4", chain, chain.Len(), len(u))
	}
	if !chain.HasUniform(0, "K1") || !chain.HasUniform(1, "Amount") || !chain.HasUniform(2, "Softness") || !chain.HasUniform(3, "Frame") {
		t.Fatal("4-effect LensChain order mismatch: want distortion, chromatic aberration, vignette, grain")
	}
	if got := u[3]["Frame"]; got != 4 {
		t.Fatalf("grain Frame uniform = %v, want 4", got)
	}
	if got := u[3]["Seed"]; got != 7 {
		t.Fatalf("grain Seed uniform = %v, want 7", got)
	}
}

func TestEnvironmentLensGrainFrameWrapsBelowFloat32Limit(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Environment: &sceneformat.EnvironmentDoc{
			Lens: &sceneformat.LensDoc{Grain: &sceneformat.FilmGrainDoc{Strength: 0.06, Seed: 7}},
		},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// postfx.FilmGrainEffect resets |Frame| >= 2^24 to 0, so LensChain must hand it a wrapped frame for the grain to keep moving.
	for _, tc := range []struct{ frame, want int }{
		{1<<24 - 1, 1<<24 - 1},
		{1 << 24, 0},
		{1<<24 + 5, 5},
		{3<<24 + 9, 9},
		{-(1 << 24) - 3, -3},
	} {
		_, u := built.Environment.LensChain(tc.frame)
		if len(u) != 1 {
			t.Fatalf("LensChain(%d) uniforms = %d, want 1", tc.frame, len(u))
		}
		if got := u[0]["Frame"]; got != tc.want {
			t.Fatalf("LensChain(%d) grain Frame uniform = %v, want %d", tc.frame, got, tc.want)
		}
	}
}
