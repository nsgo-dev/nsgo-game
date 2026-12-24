package cutscene_test

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

type staticAtlasResolver struct {
	atlases map[string]*sprite.Atlas
}

func (r staticAtlasResolver) Atlas(name string) (*sprite.Atlas, error) {
	if a, ok := r.atlases[name]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("atlas %q not found", name)
}

func makeParticleTestAtlas(frameRects map[string]image.Rectangle) *sprite.Atlas {
	maxX, maxY := 16, 16
	for _, r := range frameRects {
		if r.Max.X > maxX {
			maxX = r.Max.X
		}
		if r.Max.Y > maxY {
			maxY = r.Max.Y
		}
	}
	rgba := image.NewRGBA(image.Rect(0, 0, maxX, maxY))
	for _, r := range frameRects {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				rgba.SetRGBA(x, y, color.RGBA{R: 255, G: 200, B: 60, A: 255})
			}
		}
	}
	img := core.ImageSource{Pixels: rgba}
	frames := make(map[string]sprite.Frame, len(frameRects))
	for name, r := range frameRects {
		frames[name] = sprite.Frame{
			Name:   name,
			X:      float32(r.Min.X),
			Y:      float32(r.Min.Y),
			W:      float32(r.Dx()),
			H:      float32(r.Dy()),
			Width:  float32(r.Dx()),
			Height: float32(r.Dy()),
		}
	}
	return &sprite.Atlas{
		Image:  img,
		Frames: frames,
	}
}

func countOpaquePixels(t *testing.T, tl *cutscene.TimelinePlayer, w, h int) int {
	t.Helper()
	var d core.Drawing
	tl.DrawParticles(&d)
	if len(d.Ops) == 0 {
		return 0
	}
	img, err := mcp.RenderRGBA(&d, w, h, 0)
	if err != nil {
		t.Fatalf("mcp.RenderRGBA: %v", err)
	}
	nonTransparent := 0
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] > 0 {
			nonTransparent++
		}
	}
	return nonTransparent
}

func TestControlParticles2DAtlasFrameResolutionAndDraw(t *testing.T) {
	atlas1 := makeParticleTestAtlas(map[string]image.Rectangle{
		"hero":  image.Rect(0, 0, 16, 16),
		"spark": image.Rect(16, 0, 32, 16),
		"f0":    image.Rect(32, 0, 48, 16),
		"f1":    image.Rect(48, 0, 64, 16),
	})
	atlas2 := makeParticleTestAtlas(map[string]image.Rectangle{
		"spark": image.Rect(0, 16, 24, 40),
	})

	buildHeroScene := func() *sceneformat.BuiltScene {
		doc := &sceneformat.SceneDoc{
			Version:       sceneformat.CurrentVersion,
			VirtualWidth:  160,
			VirtualHeight: 160,
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{{
					ID: "hero",
					X:  80,
					Y:  80,
					Sprite: &sceneformat.SpriteRef{
						Atlas: "hero.atlas",
						Frame: "hero",
					},
				}},
			}},
		}
		built, err := sceneformat.Build(doc, staticAtlasResolver{atlases: map[string]*sprite.Atlas{"hero.atlas": atlas1}})
		if err != nil {
			t.Fatalf("sceneformat.Build: %v", err)
		}
		return built
	}

	makeCutscene := func(partFile string) cutscene.Cutscene {
		return cutscene.Cutscene{
			Version: 2,
			Kind:    cutscene.KindTimeline,
			Length:  cutscene.Duration(2 * time.Second),
			Tracks: []cutscene.Track{{
				ID:     "fx",
				Kind:   cutscene.TrackControl,
				Target: "hero",
				Clips: []cutscene.Clip{{
					Start:     0,
					Duration:  cutscene.Duration(2 * time.Second),
					Particles: partFile,
				}},
			}},
		}
	}

	fsys := fstest.MapFS{
		"fx/sparks.particles.yaml": {Data: []byte(`version: 1
seed: 7
rate: 60
bursts:
  - time: 0s
    count: 6
lifetimeMin: 1s
lifetimeMax: 1s
speedMin: 10
speedMax: 20
frameNames:
  - spark
`)},
		"fx/flipbook.particles.yaml": {Data: []byte(`version: 1
seed: 7
rate: 0
bursts:
  - time: 0s
    count: 4
lifetimeMin: 1s
lifetimeMax: 1s
speedMin: 5
speedMax: 10
flipbook:
  enabled: true
  fps: 12
  frameNames:
    - f0
    - f1
`)},
	}

	t.Run("frameNames on atlas-backed target spawns non-zero frames and draws pixels on step 1", func(t *testing.T) {
		tl, err := cutscene.NewTimelinePlayer(makeCutscene("fx/sparks.particles.yaml"), cutscene.TimelineTarget{
			Scene: buildHeroScene(),
			FS:    fsys,
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		tl.Play()
		tl.Update(time.Second / 60)

		ems := tl.ActiveParticleEmitters()
		if len(ems) != 1 {
			t.Fatalf("ActiveParticleEmitters = %d, want 1", len(ems))
		}
		if ems[0].Atlas != atlas1 {
			t.Fatal("expected emitter to inherit target atlas")
		}
		if len(ems[0].Frames) != 1 || ems[0].Frames[0].Name != "spark" || ems[0].Frames[0].W != 16 {
			t.Fatalf("emitter Frames = %+v, want resolved spark frame (16x16)", ems[0].Frames)
		}
		parts := ems[0].Particles()
		if len(parts) < 6 {
			t.Fatalf("step 1 particle count = %d, want >= 6 (t=0 burst)", len(parts))
		}
		for i, pt := range parts {
			if !(pt.Frame.W > 0) || !(pt.Frame.H > 0) {
				t.Fatalf("particle[%d] has zero frame: %+v", i, pt.Frame)
			}
		}
		if px := countOpaquePixels(t, tl, 160, 160); px == 0 {
			t.Fatal("DrawParticles drew 0 non-transparent pixels for frameNames clip")
		}
	})

	t.Run("flipbook.frameNames on atlas-backed target spawns non-zero frames and draws pixels on step 1", func(t *testing.T) {
		tl, err := cutscene.NewTimelinePlayer(makeCutscene("fx/flipbook.particles.yaml"), cutscene.TimelineTarget{
			Scene: buildHeroScene(),
			FS:    fsys,
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		tl.Seek(time.Second / 60)

		ems := tl.ActiveParticleEmitters()
		if len(ems) != 1 {
			t.Fatalf("ActiveParticleEmitters = %d, want 1", len(ems))
		}
		if len(ems[0].Flipbook.Frames) != 2 {
			t.Fatalf("Flipbook.Frames = %d, want 2", len(ems[0].Flipbook.Frames))
		}
		parts := ems[0].Particles()
		if len(parts) != 4 {
			t.Fatalf("step 1 flipbook burst particle count = %d, want 4", len(parts))
		}
		for i, pt := range parts {
			if !(pt.Frame.W > 0) || !(pt.Frame.H > 0) {
				t.Fatalf("flipbook particle[%d] has zero frame: %+v", i, pt.Frame)
			}
		}
		if px := countOpaquePixels(t, tl, 160, 160); px == 0 {
			t.Fatal("DrawParticles drew 0 non-transparent pixels for flipbook.frameNames clip")
		}
	})

	t.Run("OnControlParticles binds atlas before step 1 burst resolves frames and draws pixels", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name:    "world",
				Objects: []sceneformat.ObjectDoc{{ID: "hero", X: 80, Y: 80}},
			}},
		}
		for _, partFile := range []string{"fx/sparks.particles.yaml", "fx/flipbook.particles.yaml"} {
			tl, err := cutscene.NewTimelinePlayer(makeCutscene(partFile), cutscene.TimelineTarget{
				Doc: doc,
				FS:  fsys,
				OnControlParticles: func(_ cutscene.Clip, em *particles.Emitter, active bool) {
					if active {
						em.Atlas = atlas1
					}
				},
			})
			if err != nil {
				t.Fatalf("NewTimelinePlayer(%s): %v", partFile, err)
			}
			tl.Seek(time.Second / 60)
			ems := tl.ActiveParticleEmitters()
			if len(ems) != 1 || len(ems[0].Particles()) == 0 {
				t.Fatalf("%s: expected active emitter with t=0 burst particles", partFile)
			}
			for i, pt := range ems[0].Particles() {
				if !(pt.Frame.W > 0) || !(pt.Frame.H > 0) {
					t.Fatalf("%s: particle[%d] has zero frame after OnControlParticles atlas bind: %+v", partFile, i, pt.Frame)
				}
			}
			if px := countOpaquePixels(t, tl, 160, 160); px == 0 {
				t.Fatalf("%s: DrawParticles drew 0 non-transparent pixels after OnControlParticles atlas bind", partFile)
			}
		}
	})

	t.Run("OnControlParticles atlas swap re-resolves frames while explicit custom frames stay intact", func(t *testing.T) {
		// Swapping atlas on activation without touching Frames re-resolves against atlas2 (24x24).
		tlSwap, err := cutscene.NewTimelinePlayer(makeCutscene("fx/sparks.particles.yaml"), cutscene.TimelineTarget{
			Scene: buildHeroScene(),
			FS:    fsys,
			OnControlParticles: func(_ cutscene.Clip, em *particles.Emitter, active bool) {
				if active {
					em.Atlas = atlas2
				}
			},
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer(swap): %v", err)
		}
		tlSwap.Seek(time.Second / 60)
		emSwap := tlSwap.ActiveParticleEmitters()[0]
		if len(emSwap.Frames) != 1 || emSwap.Frames[0].W != 24 || emSwap.Frames[0].H != 24 {
			t.Fatalf("swapped atlas Frames = %+v, want 24x24 from atlas2", emSwap.Frames)
		}
		for i, pt := range emSwap.Particles() {
			if pt.Frame.W != 24 || pt.Frame.H != 24 {
				t.Fatalf("swapped particle[%d] frame = %+v, want 24x24", i, pt.Frame)
			}
		}

		// Explicitly binding custom Frames alongside Atlas preserves the host's custom Frames.
		customFrame := atlas1.Frames["f1"]
		tlCustom, err := cutscene.NewTimelinePlayer(makeCutscene("fx/sparks.particles.yaml"), cutscene.TimelineTarget{
			Doc: &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "hero", X: 80, Y: 80}}}},
			},
			FS: fsys,
			OnControlParticles: func(_ cutscene.Clip, em *particles.Emitter, active bool) {
				if active {
					em.Atlas = atlas1
					em.Frames = []sprite.Frame{customFrame}
				}
			},
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer(custom): %v", err)
		}
		tlCustom.Seek(time.Second / 60)
		emCustom := tlCustom.ActiveParticleEmitters()[0]
		if len(emCustom.Frames) != 1 || emCustom.Frames[0].Name != "f1" {
			t.Fatalf("custom Frames overwritten: got %+v, want [f1]", emCustom.Frames)
		}

		// Explicitly binding custom Flipbook.Frames alongside Atlas preserves the host's custom Flipbook.Frames.
		customFlipbook := []sprite.Frame{atlas1.Frames["spark"]}
		tlCustomFB, err := cutscene.NewTimelinePlayer(makeCutscene("fx/flipbook.particles.yaml"), cutscene.TimelineTarget{
			Doc: &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "hero", X: 80, Y: 80}}}},
			},
			FS: fsys,
			OnControlParticles: func(_ cutscene.Clip, em *particles.Emitter, active bool) {
				if active {
					em.Atlas = atlas1
					em.Flipbook.Frames = customFlipbook
				}
			},
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer(custom flipbook): %v", err)
		}
		tlCustomFB.Seek(time.Second / 60)
		emCustomFB := tlCustomFB.ActiveParticleEmitters()[0]
		if len(emCustomFB.Flipbook.Frames) != 1 || emCustomFB.Flipbook.Frames[0].Name != "spark" {
			t.Fatalf("custom Flipbook.Frames overwritten: got %+v, want [spark]", emCustomFB.Flipbook.Frames)
		}
	})

	t.Run("clearing Atlas or swapping to atlas missing frameNames clears stale auto-resolved frames", func(t *testing.T) {
		atlasMissing := makeParticleTestAtlas(map[string]image.Rectangle{
			"other": image.Rect(0, 0, 12, 12),
		})

		// Clearing em.Atlas = nil clears auto-resolved Frames and Flipbook.Frames.
		for _, partFile := range []string{"fx/sparks.particles.yaml", "fx/flipbook.particles.yaml"} {
			tlClear, err := cutscene.NewTimelinePlayer(makeCutscene(partFile), cutscene.TimelineTarget{
				Scene: buildHeroScene(),
				FS:    fsys,
				OnControlParticles: func(_ cutscene.Clip, em *particles.Emitter, active bool) {
					if active {
						em.Atlas = nil
					}
				},
			})
			if err != nil {
				t.Fatalf("NewTimelinePlayer(clear %s): %v", partFile, err)
			}
			tlClear.Seek(time.Second / 60)
			em := tlClear.ActiveParticleEmitters()[0]
			if len(em.Frames) != 0 || len(em.Flipbook.Frames) != 0 {
				t.Fatalf("%s: clearing Atlas left stale frames: Frames=%+v Flipbook.Frames=%+v", partFile, em.Frames, em.Flipbook.Frames)
			}
		}

		// Swapping to an atlas that lacks frameNames / flipbook.frameNames clears stale UVs from atlas1.
		for _, partFile := range []string{"fx/sparks.particles.yaml", "fx/flipbook.particles.yaml"} {
			tlMiss, err := cutscene.NewTimelinePlayer(makeCutscene(partFile), cutscene.TimelineTarget{
				Scene: buildHeroScene(),
				FS:    fsys,
				OnControlParticles: func(_ cutscene.Clip, em *particles.Emitter, active bool) {
					if active {
						em.Atlas = atlasMissing
					}
				},
			})
			if err != nil {
				t.Fatalf("NewTimelinePlayer(missing %s): %v", partFile, err)
			}
			tlMiss.Seek(time.Second / 60)
			em := tlMiss.ActiveParticleEmitters()[0]
			if len(em.Frames) != 0 || len(em.Flipbook.Frames) != 0 {
				t.Fatalf("%s: swapping to atlas without matching frames left stale UVs: Frames=%+v Flipbook.Frames=%+v", partFile, em.Frames, em.Flipbook.Frames)
			}
			for i, pt := range em.Particles() {
				if pt.Frame.W != 0 || pt.Frame.H != 0 {
					t.Fatalf("%s: particle[%d] kept stale frame from old atlas: %+v", partFile, i, pt.Frame)
				}
			}
		}
	})

	t.Run("swapping Atlas on reactivation rebinds existing sub-emitter children", func(t *testing.T) {
		subAtlas1 := makeParticleTestAtlas(map[string]image.Rectangle{
			"hero":  image.Rect(0, 0, 16, 16),
			"spark": image.Rect(16, 0, 32, 16),
			"ember": image.Rect(32, 0, 44, 12),
		})
		subAtlas2 := makeParticleTestAtlas(map[string]image.Rectangle{
			"spark": image.Rect(0, 0, 20, 20),
			"ember": image.Rect(20, 0, 48, 28),
		})
		doc := &sceneformat.SceneDoc{
			Version:       sceneformat.CurrentVersion,
			VirtualWidth:  160,
			VirtualHeight: 160,
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{{
					ID:     "hero",
					X:      80,
					Y:      80,
					Sprite: &sceneformat.SpriteRef{Atlas: "hero.atlas", Frame: "hero"},
				}},
			}},
		}
		built, err := sceneformat.Build(doc, staticAtlasResolver{atlases: map[string]*sprite.Atlas{"hero.atlas": subAtlas1}})
		if err != nil {
			t.Fatalf("sceneformat.Build: %v", err)
		}
		subCfgBytes, err := particles.MarshalConfigYAML(particles.Config{
			Seed:        7,
			Bursts:      []particles.Burst{{Time: 0, Count: 2}},
			LifetimeMin: time.Second,
			LifetimeMax: time.Second,
			FrameNames:  []string{"spark"},
			SubEmitters: []particles.SubEmitterRule{{
				Trigger:    particles.TriggerOnBirth,
				BurstCount: 1,
				Config: particles.Config{
					Seed:        11,
					LifetimeMin: time.Second,
					LifetimeMax: time.Second,
					FrameNames:  []string{"ember"},
				},
			}},
		})
		if err != nil {
			t.Fatalf("MarshalConfigYAML: %v", err)
		}
		subFS := fstest.MapFS{"fx/sub.particles.yaml": {Data: subCfgBytes}}
		subCut := cutscene.Cutscene{
			Version: 2,
			Kind:    cutscene.KindTimeline,
			Length:  cutscene.Duration(2 * time.Second),
			Tracks: []cutscene.Track{{
				Kind:   cutscene.TrackControl,
				Target: "hero",
				Clips: []cutscene.Clip{{
					Start:     cutscene.Duration(200 * time.Millisecond),
					Duration:  cutscene.Duration(500 * time.Millisecond),
					Particles: "fx/sub.particles.yaml",
				}},
			}},
		}
		activations := 0
		tl, err := cutscene.NewTimelinePlayer(subCut, cutscene.TimelineTarget{
			Scene: built,
			FS:    subFS,
			OnControlParticles: func(_ cutscene.Clip, em *particles.Emitter, active bool) {
				if active {
					activations++
					if activations == 2 {
						em.Atlas = subAtlas2
					}
				}
			},
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer(sub): %v", err)
		}

		// Activation 1: spawns child sub-emitter bound to subAtlas1 (12x12 ember).
		tl.Seek(250 * time.Millisecond)
		em := tl.ActiveParticleEmitters()[0]
		children := em.Children()
		if len(children) != 1 || children[0] == nil || children[0].Atlas != subAtlas1 {
			t.Fatalf("activation 1 child atlas mismatch: children=%+v", children)
		}
		if len(children[0].Frames) != 1 || children[0].Frames[0].W != 12 {
			t.Fatalf("activation 1 child frames = %+v, want 12x12 from subAtlas1", children[0].Frames)
		}

		// Deactivate, then reactivate with OnControlParticles swapping Atlas -> subAtlas2 (28x28 ember).
		tl.Seek(0)
		tl.Seek(250 * time.Millisecond)
		em2 := tl.ActiveParticleEmitters()[0]
		children2 := em2.Children()
		if len(children2) != 1 || children2[0] == nil || children2[0].Atlas != subAtlas2 {
			t.Fatalf("activation 2 child did not rebind to subAtlas2: atlas=%p want=%p", children2[0].Atlas, subAtlas2)
		}
		if len(children2[0].Frames) != 1 || children2[0].Frames[0].W != 28 || children2[0].Frames[0].H != 28 {
			t.Fatalf("activation 2 child frames = %+v, want 28x28 from subAtlas2", children2[0].Frames)
		}
		for i, pt := range children2[0].Particles() {
			if pt.Frame.W != 28 || pt.Frame.H != 28 {
				t.Fatalf("activation 2 child particle[%d] kept stale frame: %+v", i, pt.Frame)
			}
		}
	})
}

func TestControlParticlesWorldSpaceTrailPreservedAt120Hz(t *testing.T) {
	t.Run("2D world-space trail stays spread across odd and even 120Hz frames", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name:    "world",
				Objects: []sceneformat.ObjectDoc{{ID: "hero", X: 0, Y: 50}},
			}},
		}
		fromX, toX := float32(0), float32(600)
		y := float32(50)
		c := cutscene.Cutscene{
			Version: 2,
			Kind:    cutscene.KindTimeline,
			Length:  cutscene.Duration(time.Second),
			Tracks: []cutscene.Track{
				{
					ID:     "move",
					Kind:   cutscene.TrackActor,
					Target: "hero",
					Clips: []cutscene.Clip{{
						Start:    0,
						Duration: cutscene.Duration(time.Second),
						Action:   cutscene.ActionWalk,
						FromX:    &fromX,
						FromY:    &y,
						ToX:      &toX,
						ToY:      &y,
					}},
				},
				{
					ID:     "trail",
					Kind:   cutscene.TrackControl,
					Target: "hero",
					Clips: []cutscene.Clip{{
						Start:     0,
						Duration:  cutscene.Duration(time.Second),
						Particles: "fx/trail.particles.yaml",
					}},
				},
			},
		}
		fsys := fstest.MapFS{
			"fx/trail.particles.yaml": {Data: []byte(`version: 1
seed: 9
space: world
rate: 60
lifetimeMin: 1s
lifetimeMax: 1s
speedMin: 0
speedMax: 0
`)},
		}
		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc, FS: fsys})
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		tl.Play()
		dt := time.Second / 120
		for frame := 1; frame <= 100; frame++ {
			tl.Update(dt)
			if frame >= 40 {
				ems := tl.ActiveParticleEmitters()
				if len(ems) != 1 {
					t.Fatalf("frame %d: active emitters = %d, want 1", frame, len(ems))
				}
				parts := ems[0].Particles()
				if len(parts) < 10 {
					t.Fatalf("frame %d: live particles = %d, want >= 10", frame, len(parts))
				}
				minX, maxX := parts[0].X, parts[0].X
				for _, pt := range parts[1:] {
					minX = min(minX, pt.X)
					maxX = max(maxX, pt.X)
				}
				// Target has moved >= 200 px by frame 40; a replay-from-0 would collapse all particles to emitter.X (spread == 0).
				if spread := maxX - minX; !(spread >= 100) {
					t.Fatalf("frame %d (t=%v): world-space trail collapsed: minX=%.1f maxX=%.1f emitterX=%.1f", frame, tl.Time(), minX, maxX, ems[0].X)
				}
			}
		}
	})

	t.Run("3D world-space trail stays spread across odd and even 120Hz frames", func(t *testing.T) {
		node := scene3d.NewNode("ship")
		c, err := cutscene.Parse([]byte(`version: 2
kind: timeline
length: 1s
tracks:
  - kind: actor
    target: ship
    clips:
      - start: 0s
        duration: 1s
        action: move3d
        fromPos: [0, 0, 0]
        toPos: [60, 0, 0]
  - kind: control
    target: ship
    clips:
      - start: 0s
        duration: 1s
        particles3d: fx/trail3d.particles3d.yaml
`))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		fsys := fstest.MapFS{
			"fx/trail3d.particles3d.yaml": {Data: []byte(`version: 1
seed: 9
space: world
rate: 60
lifetimeMin: 1s
lifetimeMax: 1s
speedMin: 0
speedMax: 0
`)},
		}
		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{
				Node: func(id string) *scene3d.Node {
					if id == "ship" {
						return node
					}
					return nil
				},
			},
			FS: fsys,
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		tl.Play()
		dt := time.Second / 120
		for frame := 1; frame <= 100; frame++ {
			tl.Update(dt)
			if frame >= 40 {
				ems := tl.ActiveParticleEmitters3D()
				if len(ems) != 1 {
					t.Fatalf("frame %d: active 3D emitters = %d, want 1", frame, len(ems))
				}
				parts := ems[0].AppendParticles(nil)
				if len(parts) < 10 {
					t.Fatalf("frame %d: live 3D particles = %d, want >= 10", frame, len(parts))
				}
				minX, maxX := parts[0].Position.X, parts[0].Position.X
				for _, pt := range parts[1:] {
					minX = min(minX, pt.Position.X)
					maxX = max(maxX, pt.Position.X)
				}
				if spread := maxX - minX; !(spread >= 10) {
					t.Fatalf("frame %d (t=%v): 3D world-space trail collapsed: minX=%.2f maxX=%.2f emitterX=%.2f", frame, tl.Time(), minX, maxX, ems[0].Position.X)
				}
			}
		}
	})
}

func TestControlParticlesBackwardsSeekDeterminismAfterNon60HzUpdate(t *testing.T) {
	t.Run("2D", func(t *testing.T) {
		c := cutscene.Cutscene{
			Version: 2,
			Kind:    cutscene.KindTimeline,
			Length:  cutscene.Duration(5 * time.Second),
			Tracks: []cutscene.Track{{
				Kind: cutscene.TrackControl,
				Clips: []cutscene.Clip{{
					Start:     cutscene.Duration(500 * time.Millisecond),
					Duration:  cutscene.Duration(4 * time.Second),
					Particles: "fx/sparks.particles.yaml",
				}},
			}},
		}
		fsys := fstest.MapFS{
			"fx/sparks.particles.yaml": {Data: []byte("version: 1\nseed: 42\nrate: 50\nlifetimeMin: 1s\nlifetimeMax: 1.5s\nspeedMin: 15\nspeedMax: 30\n")},
		}
		stepped, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{FS: fsys})
		if err != nil {
			t.Fatal(err)
		}
		stepped.Play()
		for range 240 {
			stepped.Update(time.Second / 120)
		}
		for _, targetT := range []time.Duration{913 * time.Millisecond, 1417 * time.Millisecond, 700 * time.Millisecond} {
			stepped.Seek(targetT)
			fresh, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{FS: fsys})
			if err != nil {
				t.Fatal(err)
			}
			fresh.Seek(targetT)

			got := stepped.ActiveParticleEmitters()[0].Particles()
			want := fresh.ActiveParticleEmitters()[0].Particles()
			if len(got) != len(want) || len(got) == 0 {
				t.Fatalf("Seek(%v): count=%d, want %d (>0)", targetT, len(got), len(want))
			}
			for i := range want {
				if got[i].X != want[i].X || got[i].Y != want[i].Y || got[i].Age != want[i].Age {
					t.Fatalf("Seek(%v) particle[%d] differs: got=%+v want=%+v", targetT, i, got[i], want[i])
				}
			}
		}
	})

	t.Run("3D", func(t *testing.T) {
		c, err := cutscene.Parse([]byte(`version: 2
kind: timeline
length: 5s
tracks:
  - kind: control
    clips:
      - start: 0.5s
        duration: 4s
        particles3d: fx/sparks.particles3d.yaml
`))
		if err != nil {
			t.Fatal(err)
		}
		fsys := fstest.MapFS{
			"fx/sparks.particles3d.yaml": {Data: []byte("version: 1\nseed: 42\nrate: 50\nlifetimeMin: 1s\nlifetimeMax: 1.5s\nspeedMin: 1\nspeedMax: 3\n")},
		}
		stepped, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{FS: fsys})
		if err != nil {
			t.Fatal(err)
		}
		stepped.Play()
		for range 288 {
			stepped.Update(time.Second / 144)
		}
		for _, targetT := range []time.Duration{913 * time.Millisecond, 1417 * time.Millisecond, 700 * time.Millisecond} {
			stepped.Seek(targetT)
			fresh, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{FS: fsys})
			if err != nil {
				t.Fatal(err)
			}
			fresh.Seek(targetT)

			got := stepped.ActiveParticleEmitters3D()[0].AppendParticles(nil)
			want := fresh.ActiveParticleEmitters3D()[0].AppendParticles(nil)
			if len(got) != len(want) || len(got) == 0 {
				t.Fatalf("Seek(%v): 3D count=%d, want %d (>0)", targetT, len(got), len(want))
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("Seek(%v) 3D particle[%d] differs:\ngot =%#v\nwant=%#v", targetT, i, got[i], want[i])
				}
			}
		}
	})

	t.Run("sub-tick backward Seek resets on moving target to match fresh Seek", func(t *testing.T) {
		fromX, toX := float32(0), float32(1000)
		y := float32(20)
		makeScene := func() *sceneformat.SceneDoc {
			return &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers: []sceneformat.LayerDoc{{
					Name:    "world",
					Objects: []sceneformat.ObjectDoc{{ID: "hero", X: 0, Y: 20}},
				}},
			}
		}
		c := cutscene.Cutscene{
			Version: 2,
			Kind:    cutscene.KindTimeline,
			Length:  cutscene.Duration(2 * time.Second),
			Tracks: []cutscene.Track{
				{
					Kind:   cutscene.TrackActor,
					Target: "hero",
					Clips: []cutscene.Clip{{
						Start:    0,
						Duration: cutscene.Duration(2 * time.Second),
						Action:   cutscene.ActionWalk,
						FromX:    &fromX,
						FromY:    &y,
						ToX:      &toX,
						ToY:      &y,
					}},
				},
				{
					Kind:   cutscene.TrackControl,
					Target: "hero",
					Clips: []cutscene.Clip{{
						Start:     cutscene.Duration(500 * time.Millisecond),
						Duration:  cutscene.Duration(time.Second),
						Particles: "fx/burst.particles.yaml",
					}},
				},
			},
		}
		fsys := fstest.MapFS{
			"fx/burst.particles.yaml": {Data: []byte("version: 1\nseed: 7\nrate: 0\nbursts:\n  - time: 0s\n    count: 3\nlifetimeMin: 1s\nlifetimeMax: 1s\nspeedMin: 0\nspeedMax: 0\n")},
		}
		scrub, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: makeScene(), FS: fsys})
		if err != nil {
			t.Fatal(err)
		}

		// Same whole 1/60s tick: 525ms (local 25ms, 1 tick) -> 520ms (local 20ms, 1 tick).
		// Without rawTarget < pc.lastTarget reset, particles would remain at hero's X(525ms) instead of X(520ms).
		scrub.Seek(525 * time.Millisecond)
		scrub.Seek(520 * time.Millisecond)

		fresh520, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: makeScene(), FS: fsys})
		if err != nil {
			t.Fatal(err)
		}
		fresh520.Seek(520 * time.Millisecond)

		got := scrub.ActiveParticleEmitters()[0].Particles()
		want := fresh520.ActiveParticleEmitters()[0].Particles()
		if len(got) != len(want) || len(got) != 3 {
			t.Fatalf("sub-tick backward Seek(520ms): count=%d, want 3", len(got))
		}
		for i := range want {
			if got[i].X != want[i].X || got[i].Y != want[i].Y || got[i].Age != want[i].Age {
				t.Fatalf("sub-tick backward Seek(520ms) particle[%d] = %+v, want %+v", i, got[i], want[i])
			}
		}

		// Inside first tick [0, 1/60s): 510ms (0 ticks) -> 505ms (0 ticks) resets cleanly and matches fresh Seek(505ms).
		scrub.Seek(510 * time.Millisecond)
		scrub.Seek(505 * time.Millisecond)
		fresh505, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: makeScene(), FS: fsys})
		if err != nil {
			t.Fatal(err)
		}
		fresh505.Seek(505 * time.Millisecond)
		if gotN, wantN := len(scrub.ActiveParticleEmitters()[0].Particles()), len(fresh505.ActiveParticleEmitters()[0].Particles()); gotN != wantN || gotN != 0 {
			t.Fatalf("sub-tick backward Seek(505ms): count=%d, want %d (0)", gotN, wantN)
		}
		if gotX, wantX := scrub.ActiveParticleEmitters()[0].X, fresh505.ActiveParticleEmitters()[0].X; gotX != wantX {
			t.Fatalf("sub-tick backward Seek(505ms): emitter X=%.3f, want %.3f", gotX, wantX)
		}
	})
}

func TestControlParticles2DChildWorldTransform(t *testing.T) {
	f32 := func(v float32) *float32 { return &v }
	approxAngle := func(got, want, eps float32) bool {
		diff := math.Remainder(float64(got-want), 2*math.Pi)
		return math.Abs(diff) <= float64(eps)
	}

	makeDoc := func(heroX, heroY, heroRot float32, heroSX, heroSY *float32, handX, handY, handRot float32) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{{
					ID:       "hero",
					X:        heroX,
					Y:        heroY,
					Rotation: heroRot,
					ScaleX:   heroSX,
					ScaleY:   heroSY,
					Children: []sceneformat.ObjectDoc{{
						ID:       "hand",
						X:        handX,
						Y:        handY,
						Rotation: handRot,
					}},
				}},
			}},
		}
	}

	cases := []struct {
		name      string
		heroX     float32
		heroY     float32
		heroRot   float32
		heroSX    *float32
		heroSY    *float32
		handX     float32
		handY     float32
		handRot   float32
		offX      float32
		offY      float32
		baseRot   float32
		wantX     float32
		wantY     float32
		wantRot   float32
		checkMath bool
	}{
		{
			name:    "rotated 90deg parent places child emitter at world position and rotation",
			heroX:   100,
			heroY:   100,
			heroRot: float32(math.Pi / 2),
			handX:   10,
			handY:   0,
			wantX:   100,
			wantY:   110,
			wantRot: float32(math.Pi / 2),
		},
		{
			name:      "rotated non-uniformly scaled parent with child rotation clip offset and emitter base rotation",
			heroX:     100,
			heroY:     100,
			heroRot:   float32(math.Pi / 2),
			heroSX:    f32(2),
			heroSY:    f32(3),
			handX:     10,
			handY:     5,
			handRot:   float32(math.Pi / 6),
			offX:      4,
			offY:      -2,
			baseRot:   0.25,
			checkMath: true,
		},
		{
			name:    "negatively scaled parent mirrors child offset and flips emitter rotation",
			heroX:   50,
			heroY:   40,
			heroSX:  f32(-2),
			heroSY:  f32(1),
			handX:   10,
			handY:   5,
			offX:    3,
			offY:    2,
			wantX:   24, // 50 + (-2)*(10+3)
			wantY:   47, // 40 + 1*(5+2)
			wantRot: float32(math.Pi),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			partBytes, err := particles.MarshalConfigYAML(particles.Config{
				Rotation:    tc.baseRot,
				Rate:        10,
				LifetimeMin: time.Second,
				LifetimeMax: time.Second,
				Seed:        3,
			})
			if err != nil {
				t.Fatalf("MarshalConfigYAML: %v", err)
			}
			fsys := fstest.MapFS{"fx/spark.particles.yaml": {Data: partBytes}}
			c := cutscene.Cutscene{
				Version: 2,
				Kind:    cutscene.KindTimeline,
				Length:  cutscene.Duration(time.Second),
				Tracks: []cutscene.Track{{
					Kind:   cutscene.TrackControl,
					Target: "hand",
					Clips: []cutscene.Clip{{
						Start:     0,
						Duration:  cutscene.Duration(time.Second),
						Particles: "fx/spark.particles.yaml",
						OffsetX:   tc.offX,
						OffsetY:   tc.offY,
					}},
				}},
			}

			wantX, wantY, wantRot := tc.wantX, tc.wantY, tc.wantRot
			if tc.checkMath {
				refDoc := makeDoc(tc.heroX, tc.heroY, tc.heroRot, tc.heroSX, tc.heroSY, tc.handX, tc.handY, tc.handRot)
				parent := &refDoc.Layers[0].Objects[0]
				child := &parent.Children[0]
				world := parent.LocalTransform().Mul(child.LocalTransform())
				p := world.TransformPoint(math2d.Vec2{X: tc.offX, Y: tc.offY})
				wantX, wantY = p.X, p.Y
				wantRot = float32(math.Atan2(float64(world.B), float64(world.A))) + tc.baseRot
			}

			for _, mode := range []string{"built", "doc"} {
				t.Run(mode, func(t *testing.T) {
					doc := makeDoc(tc.heroX, tc.heroY, tc.heroRot, tc.heroSX, tc.heroSY, tc.handX, tc.handY, tc.handRot)
					target := cutscene.TimelineTarget{FS: fsys}
					if mode == "built" {
						built, err := sceneformat.Build(doc, nil)
						if err != nil {
							t.Fatalf("sceneformat.Build: %v", err)
						}
						target.Scene = built
					} else {
						target.Doc = doc
					}
					tl, err := cutscene.NewTimelinePlayer(c, target)
					if err != nil {
						t.Fatalf("NewTimelinePlayer: %v", err)
					}
					tl.Seek(200 * time.Millisecond)
					ems := tl.ActiveParticleEmitters()
					if len(ems) != 1 {
						t.Fatalf("active emitters = %d, want 1", len(ems))
					}
					if !(math.Abs(float64(ems[0].X-wantX)) <= 1e-3) || !(math.Abs(float64(ems[0].Y-wantY)) <= 1e-3) {
						t.Fatalf("emitter pos = (%.4f, %.4f), want (%.4f, %.4f)", ems[0].X, ems[0].Y, wantX, wantY)
					}
					if !approxAngle(ems[0].Rotation, wantRot, 1e-3) {
						t.Fatalf("emitter rotation = %.4f, want %.4f", ems[0].Rotation, wantRot)
					}
				})
			}
		})
	}

	t.Run("animated parent updates child emitter world transform live in both built and doc modes", func(t *testing.T) {
		anim := &resource.Animation{
			Header: resource.NewHeader(resource.KindAnimation),
			Length: 1,
			Tracks: []resource.Track{{
				Property: "rotation",
				Keys: []resource.Key{
					{Time: 0, Value: 0},
					{Time: 1, Value: float32(math.Pi / 2)},
				},
			}},
		}
		animBytes, err := resource.Encode(anim)
		if err != nil {
			t.Fatalf("resource.Encode: %v", err)
		}
		fromX, toX := float32(10), float32(110)
		fromY, toY := float32(20), float32(20)
		c := cutscene.Cutscene{
			Version: 2,
			Kind:    cutscene.KindTimeline,
			Length:  cutscene.Duration(time.Second),
			Tracks: []cutscene.Track{
				{
					Kind:   cutscene.TrackActor,
					Target: "hero",
					Clips: []cutscene.Clip{{
						Start:    0,
						Duration: cutscene.Duration(time.Second),
						Action:   cutscene.ActionWalk,
						FromX:    &fromX,
						FromY:    &fromY,
						ToX:      &toX,
						ToY:      &toY,
					}},
				},
				{
					Kind:   cutscene.TrackAnimation,
					Target: "hero",
					Clips: []cutscene.Clip{{
						Start:     0,
						Duration:  cutscene.Duration(time.Second),
						Animation: "anims/turn.anim.yaml",
					}},
				},
				{
					Kind:   cutscene.TrackControl,
					Target: "hand",
					Clips: []cutscene.Clip{{
						Start:     0,
						Duration:  cutscene.Duration(time.Second),
						Particles: "fx/spark.particles.yaml",
					}},
				},
			},
		}
		fsys := fstest.MapFS{
			"anims/turn.anim.yaml":    {Data: animBytes},
			"fx/spark.particles.yaml": {Data: []byte("version: 1\nseed: 1\nrate: 10\nlifetimeMin: 1s\nlifetimeMax: 1s\n")},
		}
		for _, mode := range []string{"built", "doc"} {
			doc := makeDoc(10, 20, 0, f32(2), f32(2), 15, 0, 0)
			target := cutscene.TimelineTarget{FS: fsys}
			if mode == "built" {
				built, err := sceneformat.Build(doc, nil)
				if err != nil {
					t.Fatal(err)
				}
				target.Scene = built
			} else {
				target.Doc = doc
			}
			tl, err := cutscene.NewTimelinePlayer(c, target)
			if err != nil {
				t.Fatalf("%s: NewTimelinePlayer: %v", mode, err)
			}
			// At t=1s: hero is at (110, 20), rotated pi/2, scaled (2, 2); hand local (15, 0) -> world (110, 50), rot pi/2.
			tl.Seek(time.Second)
			em := tl.ActiveParticleEmitters()[0]
			if !(math.Abs(float64(em.X-110)) <= 1e-3) || !(math.Abs(float64(em.Y-50)) <= 1e-3) {
				t.Fatalf("%s: Seek emitter pos = (%.3f, %.3f), want (110, 50)", mode, em.X, em.Y)
			}
			if !approxAngle(em.Rotation, float32(math.Pi/2), 1e-3) {
				t.Fatalf("%s: Seek emitter rotation = %.4f, want %.4f", mode, em.Rotation, math.Pi/2)
			}

			// Play() + Update(dt) tracks the animated parent identically across steps.
			tl.Reset()
			tl.Play()
			for range 60 {
				tl.Update(time.Second / 60)
			}
			emPlay := tl.ActiveParticleEmitters()[0]
			if !(math.Abs(float64(emPlay.X-110)) <= 1e-3) || !(math.Abs(float64(emPlay.Y-50)) <= 1e-3) {
				t.Fatalf("%s: Update emitter pos = (%.3f, %.3f), want (110, 50)", mode, emPlay.X, emPlay.Y)
			}
			if !approxAngle(emPlay.Rotation, float32(math.Pi/2), 1e-3) {
				t.Fatalf("%s: Update emitter rotation = %.4f, want %.4f", mode, emPlay.Rotation, math.Pi/2)
			}
		}
	})

	t.Run("cfg baseX/baseY apply both targeted and untargeted", func(t *testing.T) {
		partBytes, err := particles.MarshalConfigYAML(particles.Config{
			X:           3,
			Y:           4,
			Rotation:    0.5,
			Rate:        10,
			LifetimeMin: time.Second,
			LifetimeMax: time.Second,
			Seed:        5,
		})
		if err != nil {
			t.Fatal(err)
		}
		fsys := fstest.MapFS{"fx/base.particles.yaml": {Data: partBytes}}

		// Untargeted: (baseX + offsetX, baseY + offsetY) and baseRot.
		cUntargeted := cutscene.Cutscene{
			Version: 2,
			Kind:    cutscene.KindTimeline,
			Length:  cutscene.Duration(time.Second),
			Tracks: []cutscene.Track{{
				Kind: cutscene.TrackControl,
				Clips: []cutscene.Clip{{
					Start:     0,
					Duration:  cutscene.Duration(time.Second),
					Particles: "fx/base.particles.yaml",
					OffsetX:   7,
					OffsetY:   -2,
				}},
			}},
		}
		tlUntargeted, err := cutscene.NewTimelinePlayer(cUntargeted, cutscene.TimelineTarget{FS: fsys})
		if err != nil {
			t.Fatal(err)
		}
		tlUntargeted.Seek(100 * time.Millisecond)
		emU := tlUntargeted.ActiveParticleEmitters()[0]
		if !(math.Abs(float64(emU.X-10)) <= 1e-4) || !(math.Abs(float64(emU.Y-2)) <= 1e-4) || !approxAngle(emU.Rotation, 0.5, 1e-4) {
			t.Fatalf("untargeted baseX/baseY emitter = (%.3f, %.3f, rot=%.3f), want (10, 2, rot=0.5)", emU.X, emU.Y, emU.Rotation)
		}

		// Targeted: local (3+7, 4-2) = (10, 2) transformed by hero at (100, 50) rotated 90deg -> (100 - 2, 50 + 10) = (98, 60).
		cTargeted := cutscene.Cutscene{
			Version: 2,
			Kind:    cutscene.KindTimeline,
			Length:  cutscene.Duration(time.Second),
			Tracks: []cutscene.Track{{
				Kind:   cutscene.TrackControl,
				Target: "hero",
				Clips: []cutscene.Clip{{
					Start:     0,
					Duration:  cutscene.Duration(time.Second),
					Particles: "fx/base.particles.yaml",
					OffsetX:   7,
					OffsetY:   -2,
				}},
			}},
		}
		for _, mode := range []string{"built", "doc"} {
			doc := &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers: []sceneformat.LayerDoc{{
					Name:    "world",
					Objects: []sceneformat.ObjectDoc{{ID: "hero", X: 100, Y: 50, Rotation: float32(math.Pi / 2)}},
				}},
			}
			target := cutscene.TimelineTarget{FS: fsys}
			if mode == "built" {
				built, err := sceneformat.Build(doc, nil)
				if err != nil {
					t.Fatal(err)
				}
				target.Scene = built
			} else {
				target.Doc = doc
			}
			tlT, err := cutscene.NewTimelinePlayer(cTargeted, target)
			if err != nil {
				t.Fatalf("%s: NewTimelinePlayer: %v", mode, err)
			}
			tlT.Seek(100 * time.Millisecond)
			emT := tlT.ActiveParticleEmitters()[0]
			wantRot := float32(math.Pi/2) + 0.5
			if !(math.Abs(float64(emT.X-98)) <= 1e-3) || !(math.Abs(float64(emT.Y-60)) <= 1e-3) || !approxAngle(emT.Rotation, wantRot, 1e-3) {
				t.Fatalf("%s: targeted baseX/baseY emitter = (%.3f, %.3f, rot=%.3f), want (98, 60, rot=%.3f)", mode, emT.X, emT.Y, emT.Rotation, wantRot)
			}
		}
	})

	t.Run("3-level parent chain grandparent -> parent -> child in doc-only and built modes", func(t *testing.T) {
		make3LevelDoc := func() *sceneformat.SceneDoc {
			return &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers: []sceneformat.LayerDoc{{
					Name: "world",
					Objects: []sceneformat.ObjectDoc{{
						ID:       "grandparent",
						X:        100,
						Y:        50,
						Rotation: float32(math.Pi / 2),
						ScaleX:   f32(2),
						ScaleY:   f32(2),
						Children: []sceneformat.ObjectDoc{{
							ID:       "parent",
							X:        10,
							Y:        0,
							Rotation: float32(math.Pi / 2),
							Children: []sceneformat.ObjectDoc{{
								ID: "child",
								X:  5,
								Y:  0,
							}},
						}},
					}},
				}},
			}
		}
		ref := make3LevelDoc()
		gp := &ref.Layers[0].Objects[0]
		par := &gp.Children[0]
		ch := &par.Children[0]
		world := gp.LocalTransform().Mul(par.LocalTransform()).Mul(ch.LocalTransform())
		wantPos := world.TransformPoint(math2d.Vec2{X: 2, Y: -1})
		wantRot := float32(math.Atan2(float64(world.B), float64(world.A)))

		fsys := fstest.MapFS{"fx/spark.particles.yaml": {Data: []byte("version: 1\nseed: 1\nrate: 10\nlifetimeMin: 1s\nlifetimeMax: 1s\n")}}
		c := cutscene.Cutscene{
			Version: 2,
			Kind:    cutscene.KindTimeline,
			Length:  cutscene.Duration(time.Second),
			Tracks: []cutscene.Track{{
				Kind:   cutscene.TrackControl,
				Target: "child",
				Clips: []cutscene.Clip{{
					Start:     0,
					Duration:  cutscene.Duration(time.Second),
					Particles: "fx/spark.particles.yaml",
					OffsetX:   2,
					OffsetY:   -1,
				}},
			}},
		}
		for _, mode := range []string{"doc", "built"} {
			doc := make3LevelDoc()
			target := cutscene.TimelineTarget{FS: fsys}
			if mode == "built" {
				built, err := sceneformat.Build(doc, nil)
				if err != nil {
					t.Fatal(err)
				}
				target.Scene = built
			} else {
				target.Doc = doc
			}
			tl, err := cutscene.NewTimelinePlayer(c, target)
			if err != nil {
				t.Fatalf("%s: NewTimelinePlayer: %v", mode, err)
			}
			tl.Seek(100 * time.Millisecond)
			em := tl.ActiveParticleEmitters()[0]
			if !(math.Abs(float64(em.X-wantPos.X)) <= 1e-3) || !(math.Abs(float64(em.Y-wantPos.Y)) <= 1e-3) {
				t.Fatalf("%s: 3-level emitter pos = (%.3f, %.3f), want (%.3f, %.3f)", mode, em.X, em.Y, wantPos.X, wantPos.Y)
			}
			if !approxAngle(em.Rotation, wantRot, 1e-3) {
				t.Fatalf("%s: 3-level emitter rot = %.4f, want %.4f", mode, em.Rotation, wantRot)
			}
		}
	})
}
