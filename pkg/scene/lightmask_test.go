package scene_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func TestLayerLightMaskDefaultsAndExplicitZero(t *testing.T) {
	// Zero-value struct literal defaults to 1 (bit 0).
	lit := &scene.Layer{Name: "literal", Visible: true}
	if got := lit.EffectiveLightMask(); got != 1 {
		t.Fatalf("struct literal EffectiveLightMask() = %#x, want 0x1", got)
	}

	// NewLayer and NewParallaxLayer initialize LightMask to 1.
	l1 := scene.NewLayer("world", scene.SpaceWorld, 0)
	if l1.LightMask != 1 || l1.EffectiveLightMask() != 1 {
		t.Fatalf("NewLayer LightMask=%#x Effective=%#x, want 0x1", l1.LightMask, l1.EffectiveLightMask())
	}
	lp := scene.NewParallaxLayer("bg", -1, 0.5, 0.5)
	if lp.LightMask != 1 || lp.EffectiveLightMask() != 1 {
		t.Fatalf("NewParallaxLayer LightMask=%#x Effective=%#x, want 0x1", lp.LightMask, lp.EffectiveLightMask())
	}

	// SetLightMask(0) marks the layer explicitly unlit.
	l1.SetLightMask(0)
	if l1.LightMask != 0 || l1.EffectiveLightMask() != 0 {
		t.Fatalf("after SetLightMask(0): LightMask=%#x Effective=%#x, want 0", l1.LightMask, l1.EffectiveLightMask())
	}

	// Direct non-zero field assignment works without calling SetLightMask.
	lit.LightMask = 1 << 2
	if got := lit.EffectiveLightMask(); got != 1<<2 {
		t.Fatalf("direct LightMask assignment = %#x, want 0x4", got)
	}

	// Nil receiver is safe.
	var nilLayer *scene.Layer
	if nilLayer.SetLightMask(2) != nil {
		t.Fatal("nil.SetLightMask must return nil")
	}
	if got := nilLayer.EffectiveLightMask(); got != 1 {
		t.Fatalf("nil.EffectiveLightMask() = %#x, want 0x1", got)
	}
}

func TestSceneDrawLitPartitionsMasksAndKeepsLayerOrder(t *testing.T) {
	var events []string
	record := func(tag string) *scene.Drawable {
		return scene.NewDrawable(func(d *core.Drawing) {
			events = append(events, tag)
		})
	}

	floor := scene.NewLayer("floor", scene.SpaceWorld, 0)
	floor.AddDrawable(record("layer:floor"))

	unlitBG := scene.NewLayer("unlit_bg", scene.SpaceWorld, 1).SetLightMask(0)
	unlitBG.AddDrawable(record("layer:unlit_bg"))

	props := scene.NewLayer("props", scene.SpaceWorld, 2) // mask 1 (same as floor)
	props.AddDrawable(record("layer:props"))

	canopy := scene.NewLayer("canopy", scene.SpaceWorld, 3).SetLightMask(2)
	canopy.AddDrawable(record("layer:canopy"))

	hud := scene.NewLayer("hud", scene.SpaceScreen, 4)
	hud.AddDrawable(record("layer:hud"))

	sc := scene.NewScene(&tilemap.Camera{X: 160, Y: 90, Width: 320, Height: 180, Zoom: 1})
	sc.AddLayer(hud)
	sc.AddLayer(canopy)
	sc.AddLayer(props)
	sc.AddLayer(unlitBG)
	sc.AddLayer(floor)

	d := core.NewDrawing(nil)
	sc.DrawLit(d, func(dst *core.Drawing, mask uint32) {
		switch mask {
		case 1:
			events = append(events, "light:mask1")
		case 2:
			events = append(events, "light:mask2")
		default:
			events = append(events, "light:other")
		}
	})

	// Layers keep their order: the unlit layer between floor and props splits them into two mask-1 runs, each lit right after it draws.
	want := []string{
		"layer:floor",
		"light:mask1",
		"layer:unlit_bg",
		"layer:props",
		"light:mask1",
		"layer:canopy",
		"light:mask2",
		"layer:hud",
	}
	if !slices.Equal(events, want) {
		t.Fatalf("DrawLit order = %v, want %v", events, want)
	}

	// Nil drawLight falls back to standard Draw order.
	events = nil
	sc.DrawLit(d, nil)
	wantRaw := []string{"layer:floor", "layer:unlit_bg", "layer:props", "layer:canopy", "layer:hud"}
	if !slices.Equal(events, wantRaw) {
		t.Fatalf("DrawLit(nil) order = %v, want %v", events, wantRaw)
	}
}

func TestSceneDrawLitScreenLayerBelowWorldStaysUnlit(t *testing.T) {
	var events []string
	record := func(tag string) *scene.Drawable {
		return scene.NewDrawable(func(d *core.Drawing) {
			events = append(events, tag)
		})
	}
	backdrop := scene.NewLayer("backdrop", scene.SpaceScreen, 0)
	backdrop.AddDrawable(record("layer:backdrop"))
	ground := scene.NewLayer("ground", scene.SpaceWorld, 1)
	ground.AddDrawable(record("layer:ground"))

	sc := scene.NewScene(&tilemap.Camera{X: 160, Y: 90, Width: 320, Height: 180, Zoom: 1})
	sc.AddLayer(ground)
	sc.AddLayer(backdrop)

	d := core.NewDrawing(nil)
	var lightTargets []*core.Drawing
	sc.DrawLit(d, func(dst *core.Drawing, mask uint32) {
		events = append(events, "light")
		lightTargets = append(lightTargets, dst)
	})
	if want := []string{"layer:backdrop", "layer:ground", "light"}; !slices.Equal(events, want) {
		t.Fatalf("DrawLit order = %v, want %v", events, want)
	}
	// The backdrop already sits in d, so the ground's light pass must run in an offscreen surface instead of darkening it.
	if len(lightTargets) != 1 || lightTargets[0] == d {
		t.Fatalf("light pass drew into the main drawing; want an isolated offscreen run")
	}
}
