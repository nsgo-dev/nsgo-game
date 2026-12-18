package cutscene_test

import (
	"bytes"
	"image"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const skinLegReproScene = `version: 4
name: Leg
layers:
  - name: main
    objects:
      - id: cam
        x: 1.2
        "y": 0.7
        posZ: 1.6
        rotY: 0.6
        rotX: -0.15
        camera:
          fov: 40
          current: true
      - id: sun
        "y": 3
        rotX: -0.9
        rotY: 0.4
        light:
          kind: directional
          shadows: true
      - id: ground
        scaleX: 2
        scaleZ: 2
        mesh: plane
      - id: hip
        "y": 1
        children:
          - id: knee
            "y": -0.38
            children:
              - id: ankle
                "y": -0.38
      - id: leg
        "y": 0.62
        scaleX: 0.08
        scaleY: 0.4
        scaleZ: 0.08
        mesh: capsule
        skin:
          joints: [hip, knee, ankle]
`

const skinLegReproCutscene = `version: 2
kind: timeline
scene: leg.scene.yaml
length: 2s
tracks:
  - id: leg_ik
    kind: ik
    upper: hip
    lower: knee
    end: ankle
    clips:
      - {start: 0s, duration: 2s, targetPos: [0.25, 0.45, 0], pole: [0, 0.6, 0.6]}
`

// TestTimelineIKSkinnedLegGolden renders #3258's minimal repro at t=1s through cutscene.NewTimelinePlayer + Seek + scenemodel.Renderer (with shadows enabled) on the software GPU and checks it against testdata/golden/skin_leg_ik.png. UPDATE_GOLDEN=1 rewrites the reference.
func TestTimelineIKSkinnedLegGolden(t *testing.T) {
	const (
		width  = 160
		height = 120
	)
	doc, err := sceneformat.Parse([]byte(skinLegReproScene))
	if err != nil {
		t.Fatalf("Parse scene: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	c, err := cutscene.Parse([]byte(skinLegReproCutscene))
	if err != nil {
		t.Fatalf("Parse cutscene: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Renderer: r, Aspect: float32(width) / float32(height)},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	renderShot := func() *image.RGBA {
		cam, ok := built.ActiveCamera(float32(width) / float32(height))
		if !ok {
			t.Fatal("ActiveCamera returned false")
		}
		r.SetViewport(float32(width), float32(height))
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		r.RecordShadows(enc)
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "skin.ik.golden",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x1e293b))}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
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
		img := image.NewRGBA(src.Bounds())
		copy(img.Pix, src.Pix)
		return img
	}

	// Render bent leg at t=1s directly on the first frame after Seek.
	tl.Seek(time.Second)
	bentImg := renderShot()
	assertGolden3D(t, gametest.GoldenPath("", "skin_leg_ik"), bentImg)

	// Seeking to 0s (or another time) and back to 1s on the same reused renderer must produce byte-identical pixels.
	tl.Seek(0)
	_ = renderShot()
	tl.Seek(time.Second)
	bentAgain := renderShot()
	if !bytes.Equal(bentImg.Pix, bentAgain.Pix) {
		t.Fatal("re-seeking to t=1s on reused renderer produced different pixels")
	}
}
