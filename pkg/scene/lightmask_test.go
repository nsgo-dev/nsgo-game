package scene_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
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

func TestSceneDrawLitRangePartitionsLayerOrderAndNegativeZ(t *testing.T) {
	var events []string
	record := func(tag string, z int) *scene.Drawable {
		dr := scene.NewDrawable(func(d *core.Drawing) {
			events = append(events, tag)
		})
		dr.Z = z
		return dr
	}

	bg := scene.NewLayer("bg", scene.SpaceWorld, -1)
	bg.AddDrawable(record("bg:z0", 0))

	floorA := scene.NewLayer("floorA", scene.SpaceWorld, 0)
	floorA.AddDrawable(record("floorA:z-5", -5))
	floorA.AddDrawable(record("floorA:z0", 0))
	floorA.AddDrawable(record("floorA:z10", 10))

	floorB := scene.NewLayer("floorB", scene.SpaceWorld, 0)
	floorB.AddDrawable(record("floorB:z0", 0))

	unlit := scene.NewLayer("unlit", scene.SpaceWorld, 1).SetLightMask(0)
	unlit.AddDrawable(record("unlit", 0))

	top := scene.NewLayer("top", scene.SpaceWorld, 2)
	top.AddDrawable(record("top:z-2", -2))
	top.AddDrawable(record("top:z3", 3))

	hud := scene.NewLayer("hud", scene.SpaceScreen, 3)
	hud.AddDrawable(record("hud", 0))

	sc := scene.NewScene(&tilemap.Camera{X: 160, Y: 90, Width: 320, Height: 180, Zoom: 1})
	sc.AddLayer(bg)
	sc.AddLayer(floorA)
	sc.AddLayer(floorB)
	sc.AddLayer(unlit)
	sc.AddLayer(top)
	sc.AddLayer(hud)

	// 1. splitZ == false: partitions by (Mask, Order) — merges floorA & floorB (both Order 0), splits -1 and 2.
	d := core.NewDrawing(nil)
	sc.DrawLitRange(d, false, func(dst *core.Drawing, r scene.LitRange) {
		if r.HasZ {
			t.Errorf("splitZ=false: unexpected HasZ=true (%+v)", r)
		}
		events = append(events, fmt.Sprintf("light:m%d:l%d", r.Mask, r.Layer))
	})
	wantLayerOnly := []string{
		"bg:z0", "light:m1:l-1",
		"floorA:z-5", "floorA:z0", "floorA:z10", "floorB:z0", "light:m1:l0",
		"unlit",
		"top:z-2", "top:z3", "light:m1:l2",
		"hud",
	}
	if !slices.Equal(events, wantLayerOnly) {
		t.Fatalf("DrawLitRange(splitZ=false) = %v, want %v", events, wantLayerOnly)
	}

	// 2. splitZ == true: splits each lit world layer by ascending Z (including negative Z and Z == 0).
	events = nil
	sc.DrawLitRange(d, true, func(dst *core.Drawing, r scene.LitRange) {
		if !r.HasZ {
			t.Errorf("splitZ=true: expected HasZ=true (%+v)", r)
		}
		events = append(events, fmt.Sprintf("light:m%d:l%d:z%d", r.Mask, r.Layer, r.Z))
	})
	wantSplitZ := []string{
		"bg:z0", "light:m1:l-1:z0",
		"floorA:z-5", "light:m1:l0:z-5",
		"floorA:z0", "light:m1:l0:z0",
		"floorA:z10", "light:m1:l0:z10",
		"floorB:z0", "light:m1:l0:z0",
		"unlit",
		"top:z-2", "light:m1:l2:z-2",
		"top:z3", "light:m1:l2:z3",
		"hud",
	}
	if !slices.Equal(events, wantSplitZ) {
		t.Fatalf("DrawLitRange(splitZ=true) = %v, want %v", events, wantSplitZ)
	}

	// 3. Batch with sprites across multiple Z values splits cleanly and restores Layer.Items.
	spNeg := sprite.NewSprite(testAtlas.Frames["hero"])
	spNeg.X, spNeg.Y, spNeg.Z = 10, 10, -3
	spZero := sprite.NewSprite(testAtlas.Frames["hero"])
	spZero.X, spZero.Y, spZero.Z = 30, 10, 0
	spPos := sprite.NewSprite(testAtlas.Frames["hero"])
	spPos.X, spPos.Y, spPos.Z = 50, 10, 7
	batch := &sprite.Batch{
		Atlas:   testAtlas,
		Sprites: []*sprite.Sprite{&spPos, &spNeg, &spZero},
	}

	batchLayer := scene.NewLayer("sprites", scene.SpaceWorld, 0)
	batchLayer.AddBatch(batch)
	scBatch := scene.NewScene(&tilemap.Camera{X: 80, Y: 40, Width: 160, Height: 80, Zoom: 1})
	scBatch.AddLayer(batchLayer)

	var seenZ []int
	scBatch.DrawLitRange(core.NewDrawing(nil), true, func(dst *core.Drawing, r scene.LitRange) {
		seenZ = append(seenZ, r.Z)
	})
	if !slices.Equal(seenZ, []int{-3, 0, 7}) {
		t.Fatalf("batch splitZ saw Zs %v, want [-3 0 7]", seenZ)
	}
	if len(batchLayer.Items) != 1 || batchLayer.Items[0].Batch != batch || len(batch.Sprites) != 3 {
		t.Fatalf("DrawLitRange mutated batchLayer.Items or batch.Sprites")
	}

	// 4. Nil drawLight falls back to Draw.
	events = nil
	sc.DrawLitRange(d, true, nil)
	wantNil := []string{"bg:z0", "floorA:z-5", "floorA:z0", "floorA:z10", "floorB:z0", "unlit", "top:z-2", "top:z3", "hud"}
	if !slices.Equal(events, wantNil) {
		t.Fatalf("DrawLitRange(nil) = %v, want %v", events, wantNil)
	}

	// 5. Filtered layer with splitZ=true captures once (no colliding FilterStack offscreen IDs)
	// and preserves the scene.DrawLit top-4-bit offscreen ID prefix across multiple isolated runs.
	filtMulti := scene.NewLayer("filt_multi", scene.SpaceWorld, 1)
	filtMulti.Filters = sprite.NewFilterStack(&sprite.DropShadowFilter{OffsetX: 2, OffsetY: 2, Alpha: 0.5})
	filtMulti.AddDrawable(record("filt_multi:z-1", -1))
	filtMulti.AddDrawable(record("filt_multi:z2", 2))

	filtSingle := scene.NewLayer("filt_single", scene.SpaceWorld, 2)
	filtSingle.Filters = sprite.NewFilterStack(&sprite.DropShadowFilter{OffsetX: 1, OffsetY: 1, Alpha: 0.5})
	filtSingle.AddDrawable(record("filt_single:z4", 4))

	scFilt := scene.NewScene(&tilemap.Camera{X: 80, Y: 40, Width: 160, Height: 80, Zoom: 1})
	baseL := scene.NewLayer("base", scene.SpaceWorld, 0)
	baseL.AddDrawable(record("base:z0", 0))
	scFilt.AddLayer(baseL)
	scFilt.AddLayer(filtMulti)
	scFilt.AddLayer(filtSingle)

	events = nil
	var gotRanges []scene.LitRange
	dFilt := core.NewDrawing(nil)
	scFilt.DrawLitRange(dFilt, true, func(dst *core.Drawing, r scene.LitRange) {
		gotRanges = append(gotRanges, r)
	})
	if len(gotRanges) != 3 {
		t.Fatalf("filtered splitZ lit passes = %d, want 3 (%+v)", len(gotRanges), gotRanges)
	}
	if gotRanges[1].HasZ {
		t.Fatalf("multi-Z filtered layer passed HasZ=true (%+v), want HasZ=false", gotRanges[1])
	}
	if !gotRanges[2].HasZ || gotRanges[2].Z != 4 {
		t.Fatalf("single-Z filtered layer range = %+v, want HasZ=true Z=4", gotRanges[2])
	}

	// Check isolated lit-run offscreen IDs (both outer litID and inner layerID) preserve
	// the reserved (1<<62)|(1<<60) prefix and FilterStack captureIDs are never reused in the same frame.
	const wantPrefix uint64 = (1 << 62) | (1 << 60)
	const filterPrefix uint64 = 1 << 60
	const top4Mask uint64 = 0xF << 60
	var seenLitIDs int
	filterIDCounts := map[uint64]int{}
	visited := map[*core.OffscreenCanvas]bool{}
	var walkOffscreens func(dr *core.Drawing)
	walkOffscreens = func(dr *core.Drawing) {
		if dr == nil {
			return
		}
		for _, img := range dr.Images {
			if img.Offscreen == nil || img.Offscreen.ID == 0 || visited[img.Offscreen] {
				continue
			}
			visited[img.Offscreen] = true
			id := img.Offscreen.ID
			switch id & top4Mask {
			case wantPrefix:
				seenLitIDs++
			case filterPrefix:
				filterIDCounts[id]++
			default:
				t.Fatalf("unexpected offscreen ID prefix 0x%x (full 0x%x)", id&top4Mask, id)
			}
			walkOffscreens(img.Offscreen.Drawing)
		}
	}
	walkOffscreens(dFilt)
	if seenLitIDs < 4 {
		t.Fatalf("expected >= 4 isolated lit-run offscreens (layerID + litID across 2 runs) with prefix 0x%x, got %d", wantPrefix, seenLitIDs)
	}
	for id, n := range filterIDCounts {
		if n > 1 {
			t.Fatalf("FilterStack offscreen ID 0x%x emitted %d times in one frame", id, n)
		}
	}
}
