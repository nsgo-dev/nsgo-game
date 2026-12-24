package scenemodel

import (
	"encoding/binary"
	"fmt"
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// shadowSoftnessScene is a 1 m cube on a 40 m ground seen from eye height 5 m away, lit only by the shadow-casting light object LIGHT (a YAML object entry) and a dim ambient term.
func shadowSoftnessScene(light string) string {
	return fmt.Sprintf(`version: 4
name: shadow_softness
environment:
  ambientColor: "#202020"
  ambientIntensity: 1
layers:
  - name: world
    objects:
%s
      - id: ground
        mesh: plane
        scaleX: 40
        scaleZ: 40
      - id: cube
        mesh: box
        "y": 0.5
        posZ: -5
      - id: cam
        "y": 1.6
        rotX: -0.22
        camera:
          projection: perspective
          fov: 50
          far: 100
          current: true
`, light)
}

// renderShadowSoftness draws shadowSoftnessScene(light) at w x h on the software device with opts.
func renderShadowSoftness(t *testing.T, light string, w, h int, opts RendererOptions) (*image.RGBA, *Renderer) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(shadowSoftnessScene(light)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("no active camera")
	}
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(func() { sr.Close() })
	r, err := NewRenderer(nil, sr.Device(), built, opts)
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	dev := sr.Device()
	enc := dev.BeginEncoder()
	r.RecordShadows(enc)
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
	return sr.Image(), r
}

// spreadPixels counts the pixels whose red channel soft makes darker, and those it makes lighter, than hard by more than 2: a wider penumbra darkens the lit ground just outside a shadow's edge and lightens the shadow just inside it.
func spreadPixels(hard, soft *image.RGBA) (darker, lighter int) {
	for i := 0; i < len(hard.Pix); i += 4 {
		switch d := int(soft.Pix[i]) - int(hard.Pix[i]); {
		case d < -2:
			darker++
		case d > 2:
			lighter++
		}
	}
	return darker, lighter
}

// TestShadowSoftnessWidensPenumbra renders a cube's shadow from a directional (single map and cascaded), a spot and a point light with and without shadow.softness on the software device and checks that softness widens every penumbra: more pixels fall between the shadow and the lit ground, and the hard and soft images differ along the edge. The directional pair is compared with testdata/golden/shadow_softness_{hard,soft}.png; UPDATE_GOLDEN=1 rewrites them.
func TestShadowSoftnessWidensPenumbra(t *testing.T) {
	const w, h = 64, 36
	sun := func(shadow string) string {
		return `      - id: sun
        rotX: -0.9
        rotY: 0.6
        light:
          kind: directional
          intensity: 3
          shadows: true
          shadow: ` + shadow
	}
	spot := func(shadow string) string {
		return `      - id: lamp
        x: -1.2
        "y": 3.5
        posZ: -5
        rotX: -1.5707963
        light:
          kind: spot
          intensity: 25
          range: 15
          outerCone: 60
          shadows: true
          shadow: ` + shadow
	}
	point := func(shadow string) string {
		return `      - id: bulb
        x: 0.8
        "y": 2.5
        posZ: -3.5
        light:
          kind: point
          intensity: 12
          range: 15
          shadows: true
          shadow: ` + shadow
	}
	// Coarse maps make a few texels of penumbra span several pixels; the cascades keep their default size, since their nearest texels are already fine.
	coarse := RendererOptions{ShadowResolution: 128, PointShadowResolution: 64}
	for _, tc := range []struct {
		name       string
		hard, soft string
		opts       RendererOptions
		golden     bool
	}{
		{"directional", sun("{maxDistance: 20}"), sun("{maxDistance: 20, softness: 2}"), coarse, true},
		{"cascaded directional", sun("{cascades: 2, maxDistance: 20}"), sun("{cascades: 2, maxDistance: 20, softness: 4}"), RendererOptions{}, false},
		{"spot", spot("{}"), spot("{softness: 2}"), coarse, false},
		{"point", point("{}"), point("{softness: 2}"), coarse, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hard, _ := renderShadowSoftness(t, tc.hard, w, h, tc.opts)
			soft, _ := renderShadowSoftness(t, tc.soft, w, h, tc.opts)
			if tc.golden {
				tol := gametest.GoldenTolerance{Channel: 3, MaxRatio: 0.005}
				gametest.AssertGoldenTolerant(t, gametest.GoldenPath("", "shadow_softness_hard"), hard, tol)
				gametest.AssertGoldenTolerant(t, gametest.GoldenPath("", "shadow_softness_soft"), soft, tol)
			}
			darker, lighter := spreadPixels(hard, soft)
			t.Logf("softness darkens %d pixels and lightens %d", darker, lighter)
			if darker < 3 || lighter < 3 {
				t.Fatalf("softness darkens %d pixels outside the shadow and lightens %d inside it; want a wider penumbra both ways", darker, lighter)
			}
		})
	}
}

// TestShadowSoftnessScalesFilterStep checks that shadow.softness reaches every shadow map's PCF tap step and that 0 keeps the default one-texel step.
func TestShadowSoftnessScalesFilterStep(t *testing.T) {
	soft, _ := newShadowSettingsRenderer(t, "\n          shadow: {softness: 2.5}", "\n          shadow: {softness: 1.5}", "\n          shadow: {softness: 3}", RendererOptions{})
	def, _ := newShadowSettingsRenderer(t, "", "", "", RendererOptions{})
	cam := shadowTestCamera()
	for _, r := range []*Renderer{soft, def} {
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
	}
	f32 := func(b []byte) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b)) }
	if got, want := f32(soft.dirShadowScratch[88:]), 2.5*f32(def.dirShadowScratch[88:]); got != want || !(got > 0) {
		t.Fatalf("directional tap step = %v, want %v", got, want)
	}
	if got, want := f32(soft.spotShadowScratch[16+72:]), 1.5*f32(def.spotShadowScratch[16+72:]); got != want || !(got > 0) {
		t.Fatalf("spot tap step = %v, want %v", got, want)
	}
	if got, want := f32(soft.ptShadowScratch[16+24:]), 3*f32(def.ptShadowScratch[16+24:]); got != want || !(got > 0) {
		t.Fatalf("point tap step = %v, want %v", got, want)
	}
	if got, want := f32(def.dirShadowScratch[88:]), float32(1)/float32(DefaultShadowResolution); got != want {
		t.Fatalf("default directional tap step = %v, want one texel %v", got, want)
	}

	cascaded, _ := newShadowSettingsRenderer(t, "\n          shadow: {cascades: 2, softness: 2}", "", "", RendererOptions{})
	if _, err := cascaded.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	if got := cascaded.csmFrame.Config.PCFSpacing; got != 2 {
		t.Fatalf("cascaded PCFSpacing = %v, want 2", got)
	}
}
