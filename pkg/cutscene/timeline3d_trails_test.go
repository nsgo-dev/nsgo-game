package cutscene_test

import (
	"bytes"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestControlParticles3DTrailsRibbonAndTubeScrubDeterminism verifies that cutscene control particles3d clips
// with ribbon and tube trails render via scenemodel.Renderer.SetParticles3D and produce identical trail geometry
// and pixels when scrubbed (Seek) as when played forward to the same time.
func TestControlParticles3DTrailsRibbonAndTubeScrubDeterminism(t *testing.T) {
	const sceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: cam
        posZ: 4
        camera:
          current: true
          fov: 60
`
	for _, mode := range []string{"ribbon", "tube"} {
		t.Run(mode, func(t *testing.T) {
			fsys := fstest.MapFS{
				"fx/trail.particles3d.yaml": {Data: []byte(`version: 1
seed: 13
rate: 0
bursts:
  - time: 0s
    count: 1
maxParticles: 4
lifetimeMin: 3s
lifetimeMax: 3s
direction: {x: 1, y: 0, z: 0}
speedMin: 3
speedMax: 3
spread: 0
color: "#33ddff"
drawPasses:
  - kind: trail
trail:
  mode: ` + mode + `
  lifetime: 1s
  minDistance: 0.05
  width: 0.35
  maxPoints: 32
  color: "#33ddff"
`)},
			}
			doc, err := sceneformat.Parse([]byte(sceneYAML))
			if err != nil {
				t.Fatalf("sceneformat.Parse: %v", err)
			}
			c, err := cutscene.Parse([]byte(`version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    clips:
      - start: 200ms
        duration: 1.5s
        particles3d: fx/trail.particles3d.yaml
        offset: [-1, 0, 0]
`))
			if err != nil {
				t.Fatalf("cutscene.Parse: %v", err)
			}

			makePlayer := func() (*cutscene.TimelinePlayer, *scenemodel.Built) {
				built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
				if err != nil {
					t.Fatalf("scenemodel.Build: %v", err)
				}
				p, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
					Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc, Aspect: 1},
					FS:      fsys,
				})
				if err != nil {
					t.Fatalf("NewTimelinePlayer: %v", err)
				}
				return p, built
			}

			targetTime := 900 * time.Millisecond
			step := time.Second / 60

			played, builtPlay := makePlayer()
			played.Play()
			for elapsed := time.Duration(0); elapsed < targetTime; elapsed += step {
				dt := step
				if rem := targetTime - elapsed; rem < dt {
					dt = rem
				}
				played.Update(dt)
			}

			scrubbed, builtScrub := makePlayer()
			scrubbed.Play()
			scrubbed.Seek(targetTime)

			playEms := played.ActiveParticleEmitters3D()
			scrubEms := scrubbed.ActiveParticleEmitters3D()
			if len(playEms) != 1 || len(scrubEms) != 1 {
				t.Fatalf("active emitters = (%d, %d), want (1, 1)", len(playEms), len(scrubEms))
			}

			cam, ok := builtPlay.ActiveCamera(1)
			if !ok {
				t.Fatal("scene has no active camera")
			}

			playVerts := playEms[0].AppendTrailVertices(nil, cam.Pos, cam.Right(), cam.Up())
			scrubVerts := scrubEms[0].AppendTrailVertices(nil, cam.Pos, cam.Right(), cam.Up())
			if len(playVerts) == 0 {
				t.Fatalf("%s trail produced 0 vertices", mode)
			}
			if !bytes.Equal(playVerts, scrubVerts) {
				t.Fatalf("%s trail scrub vertices (%d bytes) diverged from forward play (%d bytes)", mode, len(scrubVerts), len(playVerts))
			}

			render := func(p *cutscene.TimelinePlayer, built *scenemodel.Built) ([]byte, render3d.RenderStats) {
				sr := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
				defer sr.Close()
				dev := sr.Device()
				r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
					ColorFormat: gpu.FormatRGBA8Unorm,
					DepthFormat: gpu.FormatDepth24Plus,
				})
				if err != nil {
					t.Fatalf("NewRenderer: %v", err)
				}
				defer func() { _ = r.Close() }()
				r.SetViewport(64, 64)
				r.SetParticles3D(p.ActiveParticleEmitters3D()...)
				stats, err := r.PrepareScene(cam)
				if err != nil {
					t.Fatalf("PrepareScene: %v", err)
				}
				enc := dev.BeginEncoder()
				pass := enc.BeginRenderPass(gpu.RenderPassDesc{
					Label:            "cutscene3d_trail",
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
				return append([]byte(nil), sr.Image().Pix...), stats
			}

			pixPlay, statsPlay := render(played, builtPlay)
			pixScrub, statsScrub := render(scrubbed, builtScrub)
			if statsPlay.Vertices == 0 || statsPlay.Triangles == 0 {
				t.Fatalf("%s trail stats = %+v, want non-zero vertices and triangles", mode, statsPlay)
			}
			if statsPlay.Vertices != statsScrub.Vertices || statsPlay.Triangles != statsScrub.Triangles || statsPlay.TransparentDraws != statsScrub.TransparentDraws {
				t.Fatalf("%s trail stats diverged: play=%+v scrub=%+v", mode, statsPlay, statsScrub)
			}
			if !bytes.Equal(pixPlay, pixScrub) {
				t.Fatalf("%s trail rendered pixels diverged between forward play and Seek scrub", mode)
			}
			lit := 0
			for i := 0; i < len(pixPlay); i += 4 {
				if pixPlay[i] > 8 || pixPlay[i+1] > 8 || pixPlay[i+2] > 8 {
					lit++
				}
			}
			if lit < 10 {
				t.Fatalf("%s cutscene trail rendered only %d lit pixels, want >= 10", mode, lit)
			}
		})
	}
}
