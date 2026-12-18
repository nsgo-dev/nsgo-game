package cutscene_test

import (
	"image"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestTimelineFurFollowsActorTrackGolden moves and rotates a furry sphere using a cutscene actor track and verifies through scenemodel.Renderer on the software GPU that its fur and shadow move rigidly with the object. UPDATE_GOLDEN=1 rewrites the reference.
func TestTimelineFurFollowsActorTrackGolden(t *testing.T) {
	const (
		width  = 240
		height = 150
		tlText = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: ball
    clips:
      - {start: 0s, duration: 2s, action: move3d, fromPos: [-0.6, 0.65, 0], toPos: [0.6, 0.65, 0], fromRot: [0, 0, 0], toRot: [0, 1.2, 0]}
`
	)
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Name:    "CutsceneFur",
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:     "cam",
					Y:      1.5,
					PosZ:   2.8,
					RotX:   -0.42,
					Camera: &sceneformat.Camera3DDoc{Current: true, FOV: sceneformat.Float32(45)},
				},
				{
					ID:    "sun",
					RotX:  -1.05,
					RotY:  0.45,
					Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(2.4), Shadows: true},
				},
				{
					ID:     "floor",
					ScaleX: sceneformat.Float32(6),
					ScaleZ: sceneformat.Float32(6),
					Mesh:   sceneformat.MeshPlane,
				},
				{
					ID:   "ball",
					X:    -0.6,
					Y:    0.65,
					Mesh: sceneformat.MeshSphere,
					Fur: &sceneformat.FurDoc{
						Count:           6000,
						Seed:            7,
						Length:          0.16,
						LengthVariation: 0.25,
						RootWidth:       0.006,
						TipWidth:        0,
						RootColor:       "#3b2a1a",
						TipColor:        "#c8a070",
						Segments:        4,
						Droop:           0.25,
					},
				},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(width, height)

	c, err := cutscene.Parse([]byte(tlText))
	if err != nil {
		t.Fatalf("cutscene.Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Renderer: r, Aspect: float32(width) / float32(height)},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	cam, ok := built.ActiveCamera(float32(width) / float32(height))
	if !ok {
		t.Fatal("ActiveCamera returned false")
	}

	renderFrame := func(at time.Duration) *image.RGBA {
		tl.Seek(at)
		stats, err := r.PrepareScene(cam)
		if err != nil {
			t.Fatalf("PrepareScene(%v): %v", at, err)
		}
		if stats.Strands != 6000 {
			t.Fatalf("PrepareScene(%v) Strands = %d, want 6000", at, stats.Strands)
		}
		enc := sr.Device().BeginEncoder()
		r.RecordShadows(enc)
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "cutscene.fur.golden",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x141824))}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.DrawSky(pass)
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software GPU: %v", err)
		}
		src := sr.Image()
		img := image.NewRGBA(src.Bounds())
		copy(img.Pix, src.Pix)
		return img
	}

	imgStart := renderFrame(0)
	imgEnd := renderFrame(2 * time.Second)
	if got := built.Objects["ball"].WorldTransform().Pos; !got.ApproxEqual(math3d.Vec3{X: 0.6, Y: 0.65}, 1e-4) {
		t.Fatalf("ball pos at 2s = %v, want (0.6, 0.65, 0)", got)
	}

	// Confirm the furry ball moved from left half to right half between 0s and 2s.
	diff := 0
	for i := 0; i < len(imgStart.Pix); i += 4 {
		if imgStart.Pix[i] != imgEnd.Pix[i] || imgStart.Pix[i+1] != imgEnd.Pix[i+1] || imgStart.Pix[i+2] != imgEnd.Pix[i+2] {
			diff++
		}
	}
	if diff < 1500 {
		t.Fatalf("actor track changed only %d pixels between 0s and 2s, want >= 1500", diff)
	}
	assertGolden3D(t, gametest.GoldenPath("", "fur_actor_track_2s"), imgEnd)
}
