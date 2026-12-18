package cutscene_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestTimeline3DAnimationTintTrackRendersWithoutRebuild(t *testing.T) {
	const sceneYAML = `version: 4
name: TintCutscene
layers:
  - name: main
    objects:
      - id: cam
        "y": 0.5
        posZ: 4
        camera: {fov: 45, current: true}
      - id: sun
        "y": 4
        posZ: 4
        rotX: -0.7
        light: {kind: directional, intensity: 3}
      - id: box
        "y": 0.5
        mesh: box
`
	const csYAML = `version: 2
kind: timeline
length: 3s
tracks:
  - id: flash
    kind: animation
    target: box
    clips:
      - {start: 0s, duration: 2s, animation: flash.animation.yaml}
`
	anim := newLinearAnim(2, resource.Track{
		Property: animclip.PropertyTint,
		Colors: []resource.ColorKey{
			{Time: 0, Color: "#ff3030"},
			{Time: 2, Color: "#3050ff"},
		},
	})

	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse scene: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, csYAML), cutscene.TimelineTarget{
		Scene3D:       &cutscene.Scene3DTarget{Built: built},
		LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil },
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	const w, h = 64, 64
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "cutscene-tint"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(w, h)

	renderCenter := func() [3]int {
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		c := sr.Image().RGBAAt(w/2, h/2)
		return [3]int{int(c.R), int(c.G), int(c.B)}
	}

	// At t=0s, the box is tinted red.
	tl.Seek(0)
	red := renderCenter()
	if red[0] <= red[1]+50 || red[0] <= red[2]+50 {
		t.Fatalf("at 0s: center pixel = %v, want red-dominant", red)
	}

	// At t=1.99s (inside the clip, near end), the box is tinted blue without rebuilding the scene.
	tl.Seek(1990 * time.Millisecond)
	blue := renderCenter()
	if blue[2] <= blue[0]+50 || blue[2] <= blue[1]+20 {
		t.Fatalf("at 1.99s: center pixel = %v, want blue-dominant", blue)
	}

	// At t=1s (midpoint), the tint blends: red falls and blue rises, each strictly between the endpoints with a margin, so a near-endpoint pixel or a jump to an unrelated color fails.
	tl.Seek(time.Second)
	mid := renderCenter()
	const margin = 20
	if mid[0] >= red[0]-margin || mid[0] <= blue[0]+margin || mid[2] <= red[2]+margin || mid[2] >= blue[2]-margin {
		t.Fatalf("at 1s: center pixel = %v, want each of R and B strictly between %v and %v by at least %d", mid, red, blue, margin)
	}

	// Past the non-holding clip (t=2.5s), tint is restored to empty and the box renders neutral white again.
	tl.Seek(2500 * time.Millisecond)
	boxDoc := &doc.Layers[0].Objects[2]
	if boxDoc.Tint != "" {
		t.Fatalf("after non-holding clip: ObjectDoc.Tint = %q, want empty", boxDoc.Tint)
	}
	restored := renderCenter()
	if restored[0] < 100 || restored[0]-restored[1] > 5 || restored[1]-restored[0] > 5 || restored[1]-restored[2] > 5 || restored[2]-restored[1] > 5 {
		t.Fatalf("after non-holding clip: center pixel = %v, want neutral white", restored)
	}

	// Seek back into clip, then Reset restores initial tint.
	tl.Seek(500 * time.Millisecond)
	if boxDoc.Tint == "" {
		t.Fatal("at 500ms: expected non-empty ObjectDoc.Tint")
	}
	tl.Reset()
	if boxDoc.Tint != "" {
		t.Fatalf("after Reset: ObjectDoc.Tint = %q, want empty", boxDoc.Tint)
	}
}
