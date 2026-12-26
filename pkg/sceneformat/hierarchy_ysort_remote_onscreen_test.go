package sceneformat_test

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

type hierarchyFeatureResolver struct {
	atlases   map[string]*sprite.Atlas
	particles map[string]particles.Config
	skeletons map[string]*skeletal.SkeletonData
	sounds    sceneformat.SoundMap
	scenes    map[string]*sceneformat.SceneDoc
}

func (r *hierarchyFeatureResolver) Atlas(name string) (*sprite.Atlas, error) {
	if a, ok := r.atlases[name]; ok {
		return a, nil
	}
	return nil, errors.New("atlas not found: " + name)
}

func (r *hierarchyFeatureResolver) Particles(p string) (particles.Config, error) {
	if cfg, ok := r.particles[p]; ok {
		return cfg, nil
	}
	return particles.Config{}, errors.New("particles not found: " + p)
}

func (r *hierarchyFeatureResolver) Skeleton(p string) (*skeletal.SkeletonData, error) {
	if sd, ok := r.skeletons[p]; ok {
		return sd, nil
	}
	return nil, errors.New("skeleton not found: " + p)
}

func (r *hierarchyFeatureResolver) Sound(p string) (sceneformat.SoundAsset, error) {
	return r.sounds.Sound(p)
}

func (r *hierarchyFeatureResolver) Scene(p string) (*sceneformat.SceneDoc, error) {
	if sc, ok := r.scenes[p]; ok {
		return sc, nil
	}
	return nil, errors.New("scene not found: " + p)
}

func newHierarchyFeatureResolver(t *testing.T) *hierarchyFeatureResolver {
	t.Helper()
	frames := map[string]sprite.Frame{
		"a": {Name: "a", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		"b": {Name: "b", X: 16, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		"c": {Name: "c", X: 32, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		"d": {Name: "d", X: 48, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		"e": {Name: "e", X: 64, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
	}
	atlas := &sprite.Atlas{
		Image:  core.ImageSource{URI: "sheet.png"},
		Frames: frames,
	}
	skel, err := skeletal.Load([]byte(`version: 1
name: hero
bones:
  - {name: root}
slots:
  - {name: body, bone: root}
skins:
  default:
    body: {frame: c}
animations:
  walk:
    duration: 1
    bones:
      root:
        translate:
          - {time: 0, x: 0, y: 0}
          - {time: 1, x: 10, y: 0}
`))
	if err != nil {
		t.Fatalf("skeletal.Load: %v", err)
	}
	return &hierarchyFeatureResolver{
		atlases: map[string]*sprite.Atlas{"sheet": atlas},
		particles: map[string]particles.Config{
			"fx/fire.particles.yaml": {
				FrameNames:   []string{"a"},
				Rate:         0,
				MaxParticles: 32,
				LifetimeMin:  5 * time.Second,
				LifetimeMax:  5 * time.Second,
				SpeedMin:     10,
				SpeedMax:     10,
				Seed:         7,
			},
		},
		skeletons: map[string]*skeletal.SkeletonData{
			"rigs/hero.skel.yaml": skel,
		},
		scenes: map[string]*sceneformat.SceneDoc{},
	}
}

func assertNearF32(t *testing.T, label string, got, want, eps float32) {
	t.Helper()
	if !(math.Abs(float64(got-want)) <= float64(eps)) {
		t.Fatalf("%s = %v, want %v (±%v)", label, got, want, eps)
	}
}

func TestTopLevelBuiltSceneTransformVisibilityDataLayerFreeAndPool(t *testing.T) {
	res := newHierarchyFeatureResolver(t)
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  320,
		VirtualHeight: 180,
		DataLayers: []sceneformat.DataLayerDoc{
			{Name: "zone_a", State: sceneformat.DataLayerActive},
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:         "parent",
						X:          100,
						Y:          50,
						Rotation:   float32(math.Pi / 2),
						ScaleX:     sceneformat.Float32(2),
						ScaleY:     sceneformat.Float32(3),
						DataLayers: []string{"zone_a"},
						Sprite:     &sceneformat.SpriteRef{Atlas: "sheet", Frame: "a"},
						Children: []sceneformat.ObjectDoc{
							{
								ID:       "top_child",
								X:        12,
								Y:        24,
								Rotation: 0.25,
								ScaleX:   sceneformat.Float32(1.5),
								ScaleY:   sceneformat.Float32(0.5),
								TopLevel: true,
								Sprite:   &sceneformat.SpriteRef{Atlas: "sheet", Frame: "b"},
								Children: []sceneformat.ObjectDoc{
									{
										ID:     "grandchild",
										X:      10,
										Y:      0,
										Sprite: &sceneformat.SpriteRef{Atlas: "sheet", Frame: "c"},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	// Verify deterministic YAML round-trip preserves topLevel.
	enc, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	reparsed, err := sceneformat.Parse(enc)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !reparsed.Layers[0].Objects[0].Children[0].TopLevel {
		t.Fatal("TopLevel lost during YAML round-trip")
	}

	built, err := sceneformat.Build(reparsed, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	parent := built.Object("parent")
	topChild := built.Object("top_child")
	grandchild := built.Object("grandchild")

	// TopLevel child ignores parent transform; grandchild composes under TopLevel child.
	assertNearF32(t, "topChild.World.Tx", topChild.World.Tx, 12, 1e-4)
	assertNearF32(t, "topChild.World.Ty", topChild.World.Ty, 24, 1e-4)
	assertNearF32(t, "topChild.Sprite.X", topChild.Sprite.X, 12, 1e-4)
	assertNearF32(t, "topChild.Sprite.Y", topChild.Sprite.Y, 24, 1e-4)
	assertNearF32(t, "topChild.Sprite.Rotation", topChild.Sprite.Rotation, 0.25, 1e-4)
	assertNearF32(t, "topChild.Sprite.ScaleX", topChild.Sprite.ScaleX, 1.5, 1e-4)
	assertNearF32(t, "topChild.Sprite.ScaleY", topChild.Sprite.ScaleY, 0.5, 1e-4)

	expectedGrand := topChild.World.Mul(grandchild.Doc.LocalTransform())
	assertNearF32(t, "grandchild.World.Tx", grandchild.World.Tx, expectedGrand.Tx, 1e-4)
	assertNearF32(t, "grandchild.World.Ty", grandchild.World.Ty, expectedGrand.Ty, 1e-4)

	// Moving parent does not affect TopLevel child or grandchild.
	parent.Doc.X, parent.Doc.Y, parent.Doc.Rotation = 999, -500, 1.2
	parent.Sync()
	assertNearF32(t, "topChild.World.Tx after parent move", topChild.World.Tx, 12, 1e-4)
	assertNearF32(t, "topChild.World.Ty after parent move", topChild.World.Ty, 24, 1e-4)
	assertNearF32(t, "grandchild.World.Tx after parent move", grandchild.World.Tx, expectedGrand.Tx, 1e-4)

	// Visibility still inherits from parent.
	parent.Hidden = true
	parent.Sync()
	if topChild.WorldVisible || grandchild.WorldVisible {
		t.Fatalf("expected topChild/grandchild hidden when parent is hidden: %v, %v", topChild.WorldVisible, grandchild.WorldVisible)
	}
	parent.Hidden = false
	parent.Sync()
	if !topChild.WorldVisible || !grandchild.WorldVisible {
		t.Fatalf("expected topChild/grandchild visible when parent shown: %v, %v", topChild.WorldVisible, grandchild.WorldVisible)
	}

	// DataLayer state still inherits from parent.
	if err := built.SetDataLayer("zone_a", sceneformat.DataLayerLoaded); err != nil {
		t.Fatalf("SetDataLayer(loaded): %v", err)
	}
	if topChild.Active() || grandchild.Active() {
		t.Fatalf("expected topChild/grandchild inactive when parent DataLayer loaded: %v, %v", topChild.Active(), grandchild.Active())
	}
	if err := built.SetDataLayer("zone_a", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("SetDataLayer(active): %v", err)
	}
	if !topChild.Active() || !grandchild.Active() {
		t.Fatalf("expected topChild/grandchild active when parent DataLayer active")
	}

	// SpawnEntities propagates TopLevel into entities.Hierarchy2D.
	w := entities.NewWorld()
	spawned, err := sceneformat.SpawnEntities(reparsed, w)
	if err != nil {
		t.Fatalf("SpawnEntities: %v", err)
	}
	h := w.Hierarchy2D()
	h.Sync()
	wt, ok := h.WorldTransform(spawned["top_child"])
	if !ok {
		t.Fatal("missing WorldTransform for top_child entity")
	}
	assertNearF32(t, "ECS top_child X", wt.X, 12, 1e-4)
	assertNearF32(t, "ECS top_child Y", wt.Y, 24, 1e-4)

	// Freeing parent destroys TopLevel child and grandchild.
	if !built.Free("parent") {
		t.Fatal("Free(parent) returned false")
	}
	if built.Object("top_child") != nil || built.Object("grandchild") != nil {
		t.Fatal("Free(parent) did not cascade to TopLevel child/grandchild")
	}

	// InstancePool preserves TopLevel on Spawn.
	prefab := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:       "marker",
						X:        7,
						Y:        9,
						TopLevel: true,
						Sprite:   &sceneformat.SpriteRef{Atlas: "sheet", Frame: "a"},
					},
				},
			},
		},
	}
	pool, err := built.NewInstancePool(prefab, res, sceneformat.InstanceOptions{
		Layer: "world",
		World: w,
	})
	if err != nil {
		t.Fatalf("NewInstancePool: %v", err)
	}
	inst, err := pool.Spawn(300, 400)
	if err != nil {
		t.Fatalf("pool.Spawn: %v", err)
	}
	pooledMarker := inst.Root.Children[0]
	assertNearF32(t, "pooled TopLevel marker X", pooledMarker.World.Tx, 7, 1e-4)
	assertNearF32(t, "pooled TopLevel marker Y", pooledMarker.World.Ty, 9, 1e-4)
	h.Sync()
	pwt, _ := h.WorldTransform(inst.Entities[pooledMarker.ID])
	assertNearF32(t, "pooled ECS TopLevel marker X", pwt.X, 7, 1e-4)
	assertNearF32(t, "pooled ECS TopLevel marker Y", pwt.Y, 9, 1e-4)
}

func TestZAsRelativeDrawOrderHitTestAndSync(t *testing.T) {
	res := newHierarchyFeatureResolver(t)
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  200,
		VirtualHeight: 200,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:     "parent",
						X:      10,
						Y:      10,
						Z:      10,
						Sprite: &sceneformat.SpriteRef{Atlas: "sheet", Frame: "a"},
						Children: []sceneformat.ObjectDoc{
							{
								ID:          "rel_child",
								X:           0,
								Y:           0,
								Z:           5,
								ZAsRelative: true, // effective Z = 15
								Sprite:      &sceneformat.SpriteRef{Atlas: "sheet", Frame: "b"},
								Children: []sceneformat.ObjectDoc{
									{
										ID:          "rel_grandchild",
										X:           0,
										Y:           0,
										Z:           -2,
										ZAsRelative: true, // effective Z = 13
										Sprite:      &sceneformat.SpriteRef{Atlas: "sheet", Frame: "c"},
									},
								},
							},
							{
								ID:          "abs_child",
								X:           0,
								Y:           0,
								Z:           12,
								ZAsRelative: false, // effective Z = 12
								Sprite:      &sceneformat.SpriteRef{Atlas: "sheet", Frame: "d"},
							},
						},
					},
				},
			},
		},
	}

	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	parent := built.Object("parent")
	relChild := built.Object("rel_child")
	relGrand := built.Object("rel_grandchild")
	absChild := built.Object("abs_child")

	if parent.WorldZ != 10 || relChild.WorldZ != 15 || relGrand.WorldZ != 13 || absChild.WorldZ != 12 {
		t.Fatalf("WorldZ = (%d, %d, %d, %d), want (10, 15, 13, 12)", parent.WorldZ, relChild.WorldZ, relGrand.WorldZ, absChild.WorldZ)
	}

	// Expected draw order: parent(10), abs_child(12), rel_grandchild(13), rel_child(15).
	// HitTestAll must return exact reverse: rel_child, rel_grandchild, abs_child, parent.
	hits := built.HitTestAll(15, 15)
	gotIDs := make([]string, len(hits))
	for i, h := range hits {
		gotIDs[i] = h.ID
	}
	wantHits := []string{"rel_child", "rel_grandchild", "abs_child", "parent"}
	if !slices.Equal(gotIDs, wantHits) {
		t.Fatalf("HitTestAll = %v, want %v", gotIDs, wantHits)
	}

	// Verify sprite batch draw order matches ascending WorldZ.
	layer := built.Layer("world")
	var drawnFrames []string
	for _, b := range layer.Batches {
		for _, sp := range b.Sprites {
			drawnFrames = append(drawnFrames, sp.Frame.Name)
		}
	}
	wantFrames := []string{"a", "d", "c", "b"}
	if !slices.Equal(drawnFrames, wantFrames) {
		t.Fatalf("draw frame order = %v, want %v", drawnFrames, wantFrames)
	}

	// Lower parent.Z to 0 -> rel_child becomes 5, rel_grandchild becomes 3, abs_child stays 12!
	parent.Doc.Z = 0
	parent.Sync()
	if parent.WorldZ != 0 || relChild.WorldZ != 5 || relGrand.WorldZ != 3 || absChild.WorldZ != 12 {
		t.Fatalf("WorldZ after Sync = (%d, %d, %d, %d), want (0, 5, 3, 12)", parent.WorldZ, relChild.WorldZ, relGrand.WorldZ, absChild.WorldZ)
	}

	hits = built.HitTestAll(15, 15)
	gotIDs = gotIDs[:0]
	for _, h := range hits {
		gotIDs = append(gotIDs, h.ID)
	}
	wantHitsAfter := []string{"abs_child", "rel_child", "rel_grandchild", "parent"}
	if !slices.Equal(gotIDs, wantHitsAfter) {
		t.Fatalf("HitTestAll after Sync = %v, want %v", gotIDs, wantHitsAfter)
	}

	drawnFrames = drawnFrames[:0]
	for _, b := range layer.Batches {
		for _, sp := range b.Sprites {
			drawnFrames = append(drawnFrames, sp.Frame.Name)
		}
	}
	wantFramesAfter := []string{"a", "c", "b", "d"}
	if !slices.Equal(drawnFrames, wantFramesAfter) {
		t.Fatalf("draw frame order after Sync = %v, want %v", drawnFrames, wantFramesAfter)
	}
}

func extractDrawnImageOrder(d *core.Drawing) []string {
	var out []string
	names := []string{"a", "b", "c", "d", "e"}
	appendOne := func(uri string, srcX, dstY float32) {
		if uri == "tiles.png" {
			row := int(math.Round(float64(dstY))) / 16
			out = append(out, "tile_row_"+string(rune('0'+row)))
			return
		}
		if uri == "sheet.png" {
			idx := int(math.Round(float64(srcX))) / 16
			if idx >= 0 && idx < len(names) {
				out = append(out, names[idx])
			}
		}
	}
	for i := range d.Ops {
		op := &d.Ops[i]
		img := d.Image(op)
		if img == nil {
			continue
		}
		switch op.Kind {
		case core.DrawImage:
			appendOne(img.URI, op.X1, op.Y)
		case core.DrawAtlas:
			for _, sp := range d.AtlasSprites(op) {
				appendOne(img.URI, float32(sp.Rect.Origin.X), sp.Transform.TY)
			}
		}
	}
	return out
}

func TestYSortLayerTilemapInterleavingAndHitTest(t *testing.T) {
	res := newHierarchyFeatureResolver(t)
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  200,
		VirtualHeight: 200,
		Layers: []sceneformat.LayerDoc{
			{
				Name:        "world",
				YSort:       true,
				YSortOrigin: 0,
				Objects: []sceneformat.ObjectDoc{
					// High Z overrides Y even though Y is smallest.
					{
						ID:     "flying",
						X:      10,
						Y:      4,
						Z:      1,
						Sprite: &sceneformat.SpriteRef{Atlas: "sheet", Frame: "e"},
					},
					// Sprite at Y=40 (with ySortOrigin=0) -> baseline 40.
					{
						ID:     "bottom_actor",
						X:      10,
						Y:      40,
						Sprite: &sceneformat.SpriteRef{Atlas: "sheet", Frame: "b"},
					},
					// Skeleton at Y=25 -> baseline 25 (between tile row 0 at bottom=16 and tile row 1 at bottom=32).
					{
						ID: "mid_skel",
						X:  10,
						Y:  25,
						Components: map[string]any{
							sceneformat.SkeletalComponentName: map[string]any{
								"rig":   "rigs/hero.skel.yaml",
								"atlas": "sheet",
							},
						},
					},
					// Sprite at Y=20 with ySortOrigin=-15 -> baseline 5 (above tile row 0 at bottom=16!).
					{
						ID:          "top_origin",
						X:           10,
						Y:           20,
						YSortOrigin: -15,
						Sprite:      &sceneformat.SpriteRef{Atlas: "sheet", Frame: "a"},
					},
				},
			},
		},
	}

	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Attach a 1x3 Y-sorted tilemap (16x16 tiles, rows at Y=[0..16], [16..32], [32..48] with default bottom baselines 16, 32, 48).
	ts := tilemap.NewGridTileset(1, core.ImageSource{URI: "tiles.png"}, 16, 16, 1, 1)
	m := tilemap.New(1, 3, 16, 16, ts)
	tl := tilemap.NewTileLayer("props", 1, 3, []uint32{1, 1, 1})
	tl.YSort = true
	m.Layers = append(m.Layers, tl)
	built.Layer("world").Map = m

	d := core.NewDrawing(nil)
	built.Draw(d)
	gotOrder := extractDrawnImageOrder(d)
	// Expected ascending order:
	//   Z=0: top_origin(a, y=5), tile_row_0(y=16), mid_skel(c, y=25), tile_row_1(y=32), bottom_actor(b, y=40), tile_row_2(y=48)
	//   Z=1: flying(e, y=4)
	wantOrder := []string{"a", "tile_row_0", "c", "tile_row_1", "b", "tile_row_2", "e"}
	if !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("YSort interleaved draw order = %v, want %v", gotOrder, wantOrder)
	}

	// Move overlapping sprites to the exact same screen rect (10, 20) with different ySortOrigin to verify HitTest reverse order.
	topOrigin := built.Object("top_origin")
	bottomActor := built.Object("bottom_actor")
	flying := built.Object("flying")
	topOrigin.Doc.Y, topOrigin.Doc.YSortOrigin = 20, -10   // baseline 10, Z=0
	bottomActor.Doc.Y, bottomActor.Doc.YSortOrigin = 20, 5 // baseline 25, Z=0
	flying.Doc.Y = 20                                      // baseline 20, Z=1
	topOrigin.Sync()
	bottomActor.Sync()
	flying.Sync()

	hits := built.HitTestAll(15, 25)
	var hitIDs []string
	for _, h := range hits {
		hitIDs = append(hitIDs, h.ID)
	}
	// Reverse of (top_origin[Z=0,y=10], bottom_actor[Z=0,y=25,doc=1], mid_skel[Z=0,y=25,doc=2], flying[Z=1,y=20]):
	wantHits := []string{"flying", "mid_skel", "bottom_actor", "top_origin"}
	if !slices.Equal(hitIDs, wantHits) {
		t.Fatalf("HitTestAll on YSort layer = %v, want %v", hitIDs, wantHits)
	}

	// Swap ySortOrigin dynamically -> HitTest order flips immediately.
	topOrigin.Doc.YSortOrigin = 30 // baseline 50 > mid_skel(25) / bottomActor(25)
	topOrigin.Sync()
	hits = built.HitTestAll(15, 25)
	hitIDs = hitIDs[:0]
	for _, h := range hits {
		hitIDs = append(hitIDs, h.ID)
	}
	wantHitsFlipped := []string{"flying", "top_origin", "mid_skel", "bottom_actor"}
	if !slices.Equal(hitIDs, wantHitsFlipped) {
		t.Fatalf("HitTestAll after YSortOrigin flip = %v, want %v", hitIDs, wantHitsFlipped)
	}
}

func TestYSortSubtreeGodotSemanticsAndHitTest(t *testing.T) {
	res := newHierarchyFeatureResolver(t)
	// Layer YSort is false; only "container" has YSort: true.
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  200,
		VirtualHeight: 200,
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "world",
				YSort: false,
				Objects: []sceneformat.ObjectDoc{
					{
						ID:    "container",
						YSort: true,
						Children: []sceneformat.ObjectDoc{
							{
								// Nested ySort: true flattens into container's Y-sort!
								ID:    "nested",
								YSort: true,
								Children: []sceneformat.ObjectDoc{
									{
										ID:          "n_high",
										X:           10,
										Y:           10,
										YSortOrigin: 80, // baseline 90
										Sprite:      &sceneformat.SpriteRef{Atlas: "sheet", Frame: "d"},
									},
									{
										ID:          "n_low",
										X:           10,
										Y:           10,
										YSortOrigin: 0, // baseline 10
										Sprite:      &sceneformat.SpriteRef{Atlas: "sheet", Frame: "a"},
									},
								},
							},
							{
								// Non-YSort group stays grouped at group's baseline (50) even though its child has smaller baseline!
								ID:          "group",
								X:           10,
								Y:           10,
								YSort:       false,
								YSortOrigin: 40, // baseline 50
								Sprite:      &sceneformat.SpriteRef{Atlas: "sheet", Frame: "b"},
								Children: []sceneformat.ObjectDoc{
									{
										ID:          "g_child",
										X:           0,
										Y:           0,
										YSortOrigin: -50, // grouped under parent's baseline 50!
										Sprite:      &sceneformat.SpriteRef{Atlas: "sheet", Frame: "c"},
									},
								},
							},
						},
					},
					// Sibling after container in document order is NOT Y-sorted with container.
					{
						ID:          "after_container",
						X:           10,
						Y:           10,
						YSortOrigin: -100,
						Sprite:      &sceneformat.SpriteRef{Atlas: "sheet", Frame: "e"},
					},
				},
			},
		},
	}

	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	d := core.NewDrawing(nil)
	built.Draw(d)
	gotDraw := extractDrawnImageOrder(d)
	// Expected draw order:
	//   n_low(a, 10) -> group(b, 50) -> g_child(c, grouped under group at 50) -> n_high(d, 90) -> after_container(e)
	wantDraw := []string{"a", "b", "c", "d", "e"}
	if !slices.Equal(gotDraw, wantDraw) {
		t.Fatalf("subtree YSort draw order = %v, want %v", gotDraw, wantDraw)
	}

	hits := built.HitTestAll(15, 15)
	var hitIDs []string
	for _, h := range hits {
		hitIDs = append(hitIDs, h.ID)
	}
	wantHits := []string{"after_container", "n_high", "g_child", "group", "n_low"}
	if !slices.Equal(hitIDs, wantHits) {
		t.Fatalf("subtree YSort HitTestAll = %v, want %v", hitIDs, wantHits)
	}
}

func TestYSortOriginValidationRejectsNonFinite(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	cases := []struct {
		name     string
		doc      *sceneformat.SceneDoc
		wantPath string
	}{
		{
			name: "layer NaN",
			doc: &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers:  []sceneformat.LayerDoc{{Name: "l", YSortOrigin: nan}},
			},
			wantPath: "layers.0.ySortOrigin",
		},
		{
			name: "object Inf",
			doc: &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers: []sceneformat.LayerDoc{{
					Name:    "l",
					Objects: []sceneformat.ObjectDoc{{ID: "o", YSortOrigin: inf}},
				}},
			},
			wantPath: "layers.0.objects.0.ySortOrigin",
		},
		{
			name: "layerOverride NaN",
			doc: &sceneformat.SceneDoc{
				Version:  sceneformat.CurrentVersion,
				Inherits: "base.scene.yaml",
				LayerOverrides: map[string]sceneformat.LayerOverride{
					"l": {YSortOrigin: &nan},
				},
			},
			wantPath: "layerOverrides.l.ySortOrigin",
		},
		{
			name: "objectOverride Inf",
			doc: &sceneformat.SceneDoc{
				Version:  sceneformat.CurrentVersion,
				Inherits: "base.scene.yaml",
				Overrides: map[string]sceneformat.ObjectOverride{
					"o": {YSortOrigin: &inf},
				},
			},
			wantPath: "overrides.o.ySortOrigin",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := sceneformat.Validate(tc.doc)
			if err == nil {
				t.Fatal("expected validation error, got nil")
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("expected *FieldError, got %T: %v", err, err)
			}
			if got := strings.Join(fe.Path, "."); got != tc.wantPath {
				t.Fatalf("FieldError.Path = %q, want %q (err: %v)", got, tc.wantPath, err)
			}
		})
	}
}

func TestHierarchyFieldsOverrideResolveAndMerge(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "hero", X: 10, Y: 20},
				},
			},
		},
	}
	res := &hierarchyFeatureResolver{
		scenes: map[string]*sceneformat.SceneDoc{"base.scene.yaml": base},
	}
	ySortTrue := true
	topLevelTrue := true
	zRelTrue := true
	layerOrigin := float32(8)
	objOrigin := float32(-4)
	child := &sceneformat.SceneDoc{
		Version:  sceneformat.CurrentVersion,
		Inherits: "base.scene.yaml",
		LayerOverrides: map[string]sceneformat.LayerOverride{
			"world": {YSort: &ySortTrue, YSortOrigin: &layerOrigin},
		},
		Overrides: map[string]sceneformat.ObjectOverride{
			"hero": {
				TopLevel:    &topLevelTrue,
				ZAsRelative: &zRelTrue,
				YSort:       &ySortTrue,
				YSortOrigin: &objOrigin,
			},
		},
	}
	resolved, err := sceneformat.Resolve(child, res)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	rl := resolved.Layers[0]
	ro := rl.Objects[0]
	if !rl.YSort || rl.YSortOrigin != 8 {
		t.Fatalf("resolved layer YSort=%v Origin=%v, want true, 8", rl.YSort, rl.YSortOrigin)
	}
	if !ro.TopLevel || !ro.ZAsRelative || !ro.YSort || ro.YSortOrigin != -4 {
		t.Fatalf("resolved object = (%v, %v, %v, %v), want (true, true, true, -4)", ro.TopLevel, ro.ZAsRelative, ro.YSort, ro.YSortOrigin)
	}

	// 3-way merge combines independent edits on the new fields cleanly.
	ours := base.Clone()
	ours.Layers[0].YSort = true
	ours.Layers[0].Objects[0].TopLevel = true
	ours.Layers[0].Objects[0].YSortOrigin = 12

	theirs := base.Clone()
	theirs.Layers[0].YSortOrigin = 6
	theirs.Layers[0].Objects[0].ZAsRelative = true
	theirs.Layers[0].Objects[0].YSort = true

	merged, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(merged.Conflicts) != 0 {
		t.Fatalf("unexpected merge conflicts: %+v", merged.Conflicts)
	}
	ml := merged.Doc.Layers[0]
	mo := ml.Objects[0]
	if !ml.YSort || ml.YSortOrigin != 6 || !mo.TopLevel || !mo.ZAsRelative || !mo.YSort || mo.YSortOrigin != 12 {
		t.Fatalf("merged fields mismatch: layer=(%v,%v) obj=(%v,%v,%v,%v)", ml.YSort, ml.YSortOrigin, mo.TopLevel, mo.ZAsRelative, mo.YSort, mo.YSortOrigin)
	}
}

func TestRemoteTransform2DChannelsCrossLayerPrefabCycleAndFree(t *testing.T) {
	// 1. Strict YAML parsing, validation, and deterministic round-trip.
	validYAML := `version: 4
layers:
  - name: world
    objects:
      - id: pivot
        x: 100
        y: 50
        rotation: 0.5
        scaleX: 2
        scaleY: 2
        children:
          - id: driver
            x: 10
            y: 0
            components:
              remote_transform2d:
                version: 1
                remotePath: target_pos_only
                updatePosition: true
                updateRotation: false
                updateScale: false
                useGlobalCoordinates: true
                enabled: true
          - id: driver_full
            x: 20
            y: 5
            rotation: 0.25
            scaleX: 1.5
            scaleY: 0.5
            components:
              remote_transform2d:
                remotePath: target_full
                useGlobalCoordinates: false
  - name: overlay
    order: 10
    objects:
      - id: target_pos_only
        x: 0
        y: 0
        rotation: 1.25
        scaleX: 3
        scaleY: 4
      - id: target_full
        x: 0
        y: 0
`
	reg := sceneformat.RemoteTransform2DComponentRegistry()
	doc, err := sceneformat.ParseWith([]byte(validYAML), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith valid remote_transform2d: %v", err)
	}
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse round-trip: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if string(enc1) != string(enc2) {
		t.Fatalf("non-deterministic YAML round-trip:\n%s\nvs\n%s", enc1, enc2)
	}

	// Unknown field refused with FieldError.
	badField := strings.Replace(validYAML, "enabled: true", "bogusField: 1", 1)
	if _, err := sceneformat.Parse([]byte(badField)); err == nil {
		t.Fatal("expected unknown field error on remote_transform2d")
	} else {
		var fe *sceneformat.FieldError
		if !errors.As(err, &fe) {
			t.Fatalf("expected *FieldError for unknown field, got %T: %v", err, err)
		}
	}

	// Self-targeting refused with FieldError.
	selfYAML := `version: 4
layers:
  - name: world
    objects:
      - id: self_obj
        components:
          remote_transform2d:
            remotePath: self_obj
`
	if _, err := sceneformat.Parse([]byte(selfYAML)); err == nil {
		t.Fatal("expected self-targeting error on remote_transform2d")
	} else {
		var fe *sceneformat.FieldError
		if !errors.As(err, &fe) {
			t.Fatalf("expected *FieldError for self-targeting, got %T: %v", err, err)
		}
	}

	// 2. Cross-layer sync + selective channels + global vs local coordinates.
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	driver := built.Object("driver")
	targetPos := built.Object("target_pos_only")
	targetFull := built.Object("target_full")

	// Global position synced across layers; rotation and scale left untouched!
	assertNearF32(t, "targetPos.World.Tx", targetPos.World.Tx, driver.World.Tx, 1e-3)
	assertNearF32(t, "targetPos.World.Ty", targetPos.World.Ty, driver.World.Ty, 1e-3)
	assertNearF32(t, "targetPos.Doc.Rotation preserved", targetPos.Doc.Rotation, 1.25, 1e-4)
	assertNearF32(t, "targetPos.Doc.ScaleX preserved", targetPos.Doc.EffectiveScaleX(), 3, 1e-4)
	assertNearF32(t, "targetPos.Doc.ScaleY preserved", targetPos.Doc.EffectiveScaleY(), 4, 1e-4)

	// Local coordinates synced directly from driver_full.
	assertNearF32(t, "targetFull.Doc.X", targetFull.Doc.X, 20, 1e-4)
	assertNearF32(t, "targetFull.Doc.Y", targetFull.Doc.Y, 5, 1e-4)
	assertNearF32(t, "targetFull.Doc.Rotation", targetFull.Doc.Rotation, 0.25, 1e-4)
	assertNearF32(t, "targetFull.Doc.ScaleX", targetFull.Doc.EffectiveScaleX(), 1.5, 1e-4)
	assertNearF32(t, "targetFull.Doc.ScaleY", targetFull.Doc.EffectiveScaleY(), 0.5, 1e-4)

	// Moving pivot and calling Sync pushes through driver to target_pos_only automatically.
	pivot := built.Object("pivot")
	pivot.Doc.X = 250
	pivot.Sync()
	assertNearF32(t, "targetPos.World.Tx after pivot Sync", targetPos.World.Tx, driver.World.Tx, 1e-3)

	// 3. Prefab/instance prefix rewriting via Resolve and Instantiate.
	prefab := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "src",
						X:  15,
						Y:  25,
						Components: map[string]any{
							sceneformat.RemoteTransform2DComponentName: map[string]any{
								"remotePath": "dst",
							},
						},
					},
					{ID: "dst", X: 0, Y: 0},
				},
			},
		},
	}
	inst, err := built.Instantiate(prefab, nil, sceneformat.InstanceOptions{
		Layer:  "world",
		Prefix: "rig1",
		X:      100,
		Y:      200,
	})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	instSrc := built.Object("rig1/src")
	instDst := built.Object("rig1/dst")
	if instSrc == nil || instDst == nil {
		t.Fatalf("missing instanced objects: %v %v", instSrc, instDst)
	}
	assertNearF32(t, "instanced remote dst.World.Tx", instDst.World.Tx, 115, 1e-3)
	assertNearF32(t, "instanced remote dst.World.Ty", instDst.World.Ty, 225, 1e-3)
	_ = inst

	// 4. Freeing target or source is safe and stops syncing without panic.
	if !built.Free("target_pos_only") {
		t.Fatal("Free(target_pos_only) returned false")
	}
	pivot.Doc.X = 300
	pivot.Sync()
	built.Update(time.Second / 60)
	built.Step(time.Second / 60)
	if !built.Free("driver") {
		t.Fatal("Free(driver) returned false")
	}
	built.Update(time.Second / 60)

	// 5. Mutual cycle A -> B -> A must not recurse infinitely or panic.
	cycleDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "a",
						X:  10,
						Y:  20,
						Components: map[string]any{
							sceneformat.RemoteTransform2DComponentName: map[string]any{"remotePath": "b"},
						},
					},
					{
						ID: "b",
						X:  50,
						Y:  60,
						Components: map[string]any{
							sceneformat.RemoteTransform2DComponentName: map[string]any{"remotePath": "a"},
						},
					},
				},
			},
		},
	}
	cycleBuilt, err := sceneformat.Build(cycleDoc, nil)
	if err != nil {
		t.Fatalf("Build cycle: %v", err)
	}
	cycleBuilt.Object("a").Doc.X = 77
	cycleBuilt.Object("a").Sync()
	cycleBuilt.Update(time.Second / 60)
	cycleBuilt.Step(time.Second / 60)
	assertNearF32(t, "cycle b.World.Tx", cycleBuilt.Object("b").World.Tx, 77, 1e-3)
}

type staticActionInput struct {
	pressed map[string]bool
}

func (s staticActionInput) Pressed(action string) bool      { return s.pressed[action] }
func (s staticActionInput) JustPressed(action string) bool  { return false }
func (s staticActionInput) JustReleased(action string) bool { return false }
func (s staticActionInput) Axis(action string) float64      { return 0 }

func TestOnScreenSubtreeAllTargetsNestedAndFree(t *testing.T) {
	res := newHierarchyFeatureResolver(t)
	_, mixer, fx := startTestSoundMixer(t)
	res.sounds = sceneformat.SoundMap{
		"sounds/hum.sound.yaml": {Effect: fx},
	}

	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  320,
		VirtualHeight: 180,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "room_root",
						X:  1000, // Off-screen (view is [0, 320) x [0, 180))
						Y:  500,
						Components: map[string]any{
							sceneformat.OnScreenComponentName: map[string]any{
								"x":       -8.0,
								"y":       -8.0,
								"width":   16.0,
								"height":  16.0,
								"subtree": true,
								"pause": []string{
									"particles",
									"skeleton",
									"behaviors",
									"controllers",
									"path_follow",
									"sound",
									"physics",
								},
							},
						},
						Children: []sceneformat.ObjectDoc{
							{
								ID:        "torch",
								Particles: &sceneformat.ParticlesRef{File: "fx/fire.particles.yaml", Atlas: "sheet"},
							},
							{
								ID: "rig",
								Components: map[string]any{
									sceneformat.SkeletalComponentName: map[string]any{
										"rig":       "rigs/hero.skel.yaml",
										"atlas":     "sheet",
										"animation": "walk",
										"loop":      true,
									},
								},
							},
							{
								ID: "mover",
								Components: map[string]any{
									sceneformat.BulletComponentName: map[string]any{
										"version": 1,
										"speed":   120.0,
										"angle":   0.0,
									},
								},
							},
							{
								ID: "walker",
								Components: map[string]any{
									sceneformat.EightDirectionComponentName: map[string]any{
										"version":  1,
										"maxSpeed": 120.0,
									},
								},
							},
							{
								ID: "rail",
								Components: map[string]any{
									sceneformat.Path2DComponentName: map[string]any{
										"version": 1,
										"points": []any{
											map[string]any{"x": 0.0, "y": 0.0},
											map[string]any{"x": 200.0, "y": 0.0},
										},
									},
								},
								Children: []sceneformat.ObjectDoc{
									{
										ID: "follower",
										Components: map[string]any{
											sceneformat.PathFollow2DComponentName: map[string]any{
												"version": 1,
												"speed":   100.0,
											},
										},
									},
								},
							},
							{
								ID: "hum",
								Components: map[string]any{
									sceneformat.SoundComponentName: map[string]any{
										"sound":    "sounds/hum.sound.yaml",
										"autoplay": true,
										"loop":     true,
										"far":      5000.0,
									},
								},
							},
							{
								ID: "dyn_box",
								Components: map[string]any{
									"collider2d": map[string]any{"version": 1, "shape": "box", "width": 16.0, "height": 16.0},
									"body2d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0, "gravityScale": 0.0, "vx": 100.0},
								},
							},
							{
								ID: "kin_box",
								Components: map[string]any{
									"collider2d": map[string]any{"version": 1, "shape": "box", "width": 16.0, "height": 16.0},
									"body2d":     map[string]any{"version": 1, "kind": "kinematic", "vx": 80.0},
								},
							},
						},
					},
				},
			},
		},
	}

	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.SoundMixer = mixer
	built.Input = staticActionInput{pressed: map[string]bool{"move_right": true}}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	const dt = time.Second / 60

	roomRoot := built.Object("room_root")
	torch := built.Object("torch")
	rig := built.Object("rig")
	mover := built.Object("mover")
	walker := built.Object("walker")
	follower := built.Object("follower")
	hum := built.Object("hum")

	torch.Emitter.Burst(4)
	dynStartX := ps.RigidBodies2D["dyn_box"].X
	kinStartX := ps.Bodies2D["kin_box"].Shape.Bounds().X

	// While room_root is off-screen, EVERY descendant target must remain frozen.
	for range 15 {
		built.Update(dt)
		built.Step(dt)
		ps.Step(dt)
	}
	for i, p := range torch.Emitter.Particles() {
		if p.Age != 0 {
			t.Fatalf("off-screen descendant particle %d aged to %v", i, p.Age)
		}
	}
	if bone, _ := rig.Skeleton.LocalBone("root"); bone.X != 0 {
		t.Fatalf("off-screen descendant skeleton advanced to X=%v", bone.X)
	}
	if mover.Doc.X != 0 {
		t.Fatalf("off-screen descendant bullet moved to X=%v", mover.Doc.X)
	}
	if walker.Doc.X != 0 {
		t.Fatalf("off-screen descendant eight_direction moved to X=%v", walker.Doc.X)
	}
	if follower.Doc.X != 0 {
		t.Fatalf("off-screen descendant path_follow2d moved to X=%v", follower.Doc.X)
	}
	if hum.SoundEmitter.Playing() {
		t.Fatal("off-screen descendant sound emitter should be paused")
	}
	assertNearF32(t, "off-screen dynamic body X", ps.RigidBodies2D["dyn_box"].X, dynStartX, 1e-3)
	assertNearF32(t, "off-screen kinematic body X", ps.Bodies2D["kin_box"].Shape.Bounds().X, kinStartX, 1e-3)

	// Move room_root on-screen -> all 7 descendant subsystems resume cleanly!
	roomRoot.Doc.X, roomRoot.Doc.Y = 100, 80
	roomRoot.Sync()
	// Sync physics bodies to new position before stepping on-screen.
	dynStartX = ps.RigidBodies2D["dyn_box"].X
	kinStartX = ps.Bodies2D["kin_box"].Shape.Bounds().X
	for range 15 {
		built.Update(dt)
		built.Step(dt)
		ps.Step(dt)
	}
	if torch.Emitter.Particles()[0].Age <= 0 {
		t.Fatal("on-screen descendant particles did not resume")
	}
	if bone, _ := rig.Skeleton.LocalBone("root"); !(bone.X > 0) {
		t.Fatal("on-screen descendant skeleton did not resume")
	}
	if !(mover.Doc.X > 0) {
		t.Fatal("on-screen descendant bullet did not resume")
	}
	if !(walker.Doc.X > 0) {
		t.Fatal("on-screen descendant eight_direction did not resume")
	}
	if !(follower.Doc.X > 0) {
		t.Fatal("on-screen descendant path_follow2d did not resume")
	}
	if !hum.SoundEmitter.Playing() {
		t.Fatal("on-screen descendant sound emitter did not resume")
	}
	if !(ps.RigidBodies2D["dyn_box"].X > dynStartX) {
		t.Fatalf("on-screen dynamic body did not resume (X=%v, start=%v)", ps.RigidBodies2D["dyn_box"].X, dynStartX)
	}
	if !(ps.Bodies2D["kin_box"].Shape.Bounds().X > kinStartX) {
		t.Fatalf("on-screen kinematic body did not resume (X=%v, start=%v)", ps.Bodies2D["kin_box"].Shape.Bounds().X, kinStartX)
	}

	// Move off-screen again -> freezes again without losing state.
	roomRoot.Doc.X, roomRoot.Doc.Y = 1000, 500
	roomRoot.Sync()
	built.Update(dt) // Transitions off-screen and pauses physics/sound
	frozenMoverX := mover.Doc.X
	frozenDynX := ps.RigidBodies2D["dyn_box"].X
	for range 10 {
		built.Update(dt)
		built.Step(dt)
		ps.Step(dt)
	}
	assertNearF32(t, "re-paused bullet X", mover.Doc.X, frozenMoverX, 1e-4)
	assertNearF32(t, "re-paused dynamic body X", ps.RigidBodies2D["dyn_box"].X, frozenDynX, 1e-3)
	if hum.SoundEmitter.Playing() {
		t.Fatal("re-paused sound emitter still playing")
	}

	// Freeing the off-screen subtree cleans up all notifiers & physics cleanly with no panic.
	if !built.Free("room_root") {
		t.Fatal("Free(room_root) returned false")
	}
	if len(built.Notifiers) != 0 {
		t.Fatalf("Notifiers not cleared after Free: %d", len(built.Notifiers))
	}
	built.Update(dt)
	built.Step(dt)
	ps.Step(dt)
}

func TestOnScreenNestedOverlappingNotifiersNoDoublePause(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  320,
		VirtualHeight: 180,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "outer",
						X:  1000, // Off-screen
						Y:  500,
						Components: map[string]any{
							sceneformat.OnScreenComponentName: map[string]any{
								"subtree": true,
								"pause":   []string{"behaviors", "physics"},
							},
						},
						Children: []sceneformat.ObjectDoc{
							{
								ID:       "inner",
								X:        100, // On-screen because TopLevel!
								Y:        80,
								TopLevel: true,
								Components: map[string]any{
									sceneformat.OnScreenComponentName: map[string]any{
										"subtree": true,
										"pause":   []string{"behaviors", "physics"},
									},
								},
								Children: []sceneformat.ObjectDoc{
									{
										ID: "actor",
										Components: map[string]any{
											sceneformat.BulletComponentName: map[string]any{
												"version": 1,
												"speed":   120.0,
											},
											"collider2d": map[string]any{"version": 1, "shape": "box", "width": 16.0, "height": 16.0},
											"body2d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0, "gravityScale": 0.0, "vx": 90.0},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	const dt = time.Second / 60
	outer := built.Object("outer")
	inner := built.Object("inner")
	actor := built.Object("actor")

	// Outer is off-screen, inner is on-screen -> actor must remain paused!
	startDynX := ps.RigidBodies2D["actor"].X
	for range 10 {
		built.Update(dt)
		built.Step(dt)
		ps.Step(dt)
	}
	if actor.Doc.X != 0 {
		t.Fatalf("actor moved while outer notifier off-screen: X=%v", actor.Doc.X)
	}
	assertNearF32(t, "actor physics X while outer off-screen", ps.RigidBodies2D["actor"].X, startDynX, 1e-3)

	// Both off-screen (overlapping pause) -> must not corrupt saved physics velocity.
	inner.Doc.X, inner.Doc.Y = 1000, 500
	inner.Sync()
	for range 5 {
		built.Update(dt)
		built.Step(dt)
		ps.Step(dt)
	}

	// Bring outer on-screen while inner is STILL off-screen -> actor stays paused!
	outer.Doc.X, outer.Doc.Y = 100, 80
	outer.Sync()
	for range 5 {
		built.Update(dt)
		built.Step(dt)
		ps.Step(dt)
	}
	if actor.Doc.X != 0 {
		t.Fatalf("actor moved while inner notifier off-screen: X=%v", actor.Doc.X)
	}

	// Bring inner on-screen too -> BOTH on-screen -> resumes cleanly with preserved physics velocity!
	inner.Doc.X, inner.Doc.Y = 100, 80
	inner.Sync()
	for range 10 {
		built.Update(dt)
		built.Step(dt)
		ps.Step(dt)
	}
	if !(actor.Doc.X > 0) {
		t.Fatal("actor behavior did not resume when both nested notifiers on-screen")
	}
	if !(ps.RigidBodies2D["actor"].X > startDynX) {
		t.Fatalf("actor physics did not resume with preserved velocity: X=%v start=%v", ps.RigidBodies2D["actor"].X, startDynX)
	}
}

func TestOnScreenRejectsUnknownPauseTargetWithFieldError(t *testing.T) {
	src := `version: 4
layers:
  - name: world
    objects:
      - id: watcher
        components:
          on_screen:
            subtree: true
            pause: [particles, not_a_target]
`
	_, err := sceneformat.Parse([]byte(src))
	if err == nil {
		t.Fatal("expected Parse error for unknown on_screen pause target")
	}
	var fe *sceneformat.FieldError
	if !errors.As(err, &fe) {
		t.Fatalf("expected *FieldError, got %T: %v", err, err)
	}
	if !strings.Contains(err.Error(), "not_a_target") {
		t.Fatalf("error %v does not name bad pause target", err)
	}
}

func TestOnScreenPhysicsMultiBindingDataLayerAndNoOverwrite(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  320,
		VirtualHeight: 180,
		DataLayers: []sceneformat.DataLayerDoc{
			{Name: "zone", State: sceneformat.DataLayerActive},
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					// Separate on-screen dynamic body so ps.Rigid2D.Step always runs even while combo is paused.
					{
						ID: "active_ball",
						X:  50,
						Y:  50,
						Components: map[string]any{
							"collider2d": map[string]any{"version": 1, "shape": "box", "width": 8.0, "height": 8.0},
							"body2d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0, "gravityScale": 0.0, "vx": 60.0},
						},
					},
					{
						ID:         "watcher",
						X:          1000, // Off-screen
						Y:          500,
						DataLayers: []string{"zone"},
						Components: map[string]any{
							sceneformat.OnScreenComponentName: map[string]any{
								"subtree": true,
								"pause":   []string{"physics"},
							},
						},
						Children: []sceneformat.ObjectDoc{
							{
								// Object with BOTH dynamic body2d/collider2d AND trigger2d.
								ID: "combo",
								X:  0,
								Y:  0,
								Components: map[string]any{
									"collider2d": map[string]any{"version": 1, "shape": "box", "width": 16.0, "height": 16.0},
									"body2d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0, "gravityScale": 0.0, "vx": 100.0},
									"trigger2d":  map[string]any{"version": 1, "shape": "box", "width": 20.0, "height": 20.0},
								},
							},
						},
					},
				},
			},
		},
	}

	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	const dt = time.Second / 60
	watcher := built.Object("watcher")
	combo := built.Object("combo")

	// Off-screen: both body and trigger must be removed from World2D and Rigid2D.
	built.Update(dt)
	if slices.Contains(ps.World2D.Bodies, ps.Bodies2D["combo"]) {
		t.Fatal("paused combo body still present in World2D.Bodies")
	}
	if slices.Contains(ps.World2D.Triggers, ps.Triggers2D["combo"]) {
		t.Fatal("paused combo trigger still present in World2D.Triggers")
	}
	if slices.Contains(ps.Rigid2D.Bodies, ps.RigidBodies2D["combo"]) {
		t.Fatal("paused combo rigid body still present in Rigid2D.Bodies")
	}

	// Manually move combo while paused; PhysicsScene.Step (with active_ball running) must NOT overwrite combo's Doc.X!
	combo.Doc.X = 42
	combo.Sync()
	for range 5 {
		ps.Step(dt)
	}
	assertNearF32(t, "paused combo.Doc.X not overwritten by PhysicsScene.Step", combo.Doc.X, 42, 1e-4)

	// DataLayer active -> loaded -> active while off-screen: recreated bindings must be paused cleanly with no stale state.
	if err := built.SetDataLayer("zone", sceneformat.DataLayerLoaded); err != nil {
		t.Fatalf("SetDataLayer(loaded): %v", err)
	}
	if err := built.SetDataLayer("zone", sceneformat.DataLayerActive); err != nil {
		t.Fatalf("SetDataLayer(active): %v", err)
	}
	if slices.Contains(ps.World2D.Bodies, ps.Bodies2D["combo"]) {
		t.Fatal("re-activated off-screen combo body should be paused in World2D.Bodies")
	}
	if slices.Contains(ps.World2D.Triggers, ps.Triggers2D["combo"]) {
		t.Fatal("re-activated off-screen combo trigger should be paused in World2D.Triggers")
	}

	// Bring watcher on-screen: both body and trigger resume cleanly.
	watcher.Doc.X, watcher.Doc.Y = 100, 80
	watcher.Sync()
	built.Update(dt)
	if !slices.Contains(ps.World2D.Bodies, ps.Bodies2D["combo"]) {
		t.Fatal("resumed combo body missing from World2D.Bodies")
	}
	if !slices.Contains(ps.World2D.Triggers, ps.Triggers2D["combo"]) {
		t.Fatal("resumed combo trigger missing from World2D.Triggers")
	}
	startX := ps.RigidBodies2D["combo"].X
	for range 10 {
		ps.Step(dt)
	}
	if !(ps.RigidBodies2D["combo"].X > startX) {
		t.Fatalf("resumed combo dynamic body did not advance: X=%v start=%v", ps.RigidBodies2D["combo"].X, startX)
	}
}

func TestTopLevelDynamicPhysicsBodyDoesNotTeleport(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:       "parent",
						X:        200,
						Y:        150,
						Rotation: 0.7,
						Children: []sceneformat.ObjectDoc{
							{
								ID:       "body",
								X:        10,
								Y:        20,
								TopLevel: true,
								Components: map[string]any{
									"collider2d": map[string]any{"version": 1, "shape": "box", "width": 16.0, "height": 16.0},
									"body2d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0, "gravityScale": 0.0, "vx": 60.0},
								},
							},
						},
					},
				},
			},
		},
	}

	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	body := built.Object("body")
	const dt = time.Second / 60
	for range 30 {
		ps.Step(dt)
	}
	// After 0.5s at vx=60 from (10, 20), body must be near (40, 20), NOT offset by parent's (200, 150) or rotated!
	assertNearF32(t, "TopLevel dynamic body X", body.Doc.X, 40, 1.5)
	assertNearF32(t, "TopLevel dynamic body Y", body.Doc.Y, 20, 0.5)
	assertNearF32(t, "TopLevel dynamic body World.Tx", body.World.Tx, 40, 1.5)
	assertNearF32(t, "TopLevel dynamic body World.Ty", body.World.Ty, 20, 0.5)
}

func extractDrawnImageOrderDeep(d *core.Drawing) []string {
	var out []string
	names := []string{"a", "b", "c", "d", "e"}
	var walk func(dr *core.Drawing)
	walk = func(dr *core.Drawing) {
		if dr == nil {
			return
		}
		curComp := core.CompositeSourceOver
		var compStack []core.CompositeOp
		for i := range dr.Ops {
			op := &dr.Ops[i]
			switch op.Kind {
			case core.DrawSave:
				compStack = append(compStack, curComp)
				continue
			case core.DrawRestore:
				if len(compStack) > 0 {
					curComp = compStack[len(compStack)-1]
					compStack = compStack[:len(compStack)-1]
				}
				continue
			case core.DrawComposite:
				curComp = op.Composite()
				continue
			}
			img := dr.Image(op)
			if img == nil {
				continue
			}
			if img.Offscreen != nil && img.Offscreen.Drawing != nil {
				// Skip ClipChildren mask blit (CompositeDestinationIn) so we only record painted content in order.
				if curComp != core.CompositeDestinationIn {
					walk(img.Offscreen.Drawing)
				}
				continue
			}
			switch op.Kind {
			case core.DrawImage:
				if img.URI == "sheet.png" {
					idx := int(math.Round(float64(op.X1))) / 16
					if idx >= 0 && idx < len(names) {
						out = append(out, names[idx])
					}
				} else if img.URI != "" {
					out = append(out, img.URI)
				}
			case core.DrawAtlas:
				for _, sp := range dr.AtlasSprites(op) {
					if img.URI == "sheet.png" {
						idx := int(math.Round(float64(sp.Rect.Origin.X))) / 16
						if idx >= 0 && idx < len(names) {
							out = append(out, names[idx])
						}
					} else if img.URI != "" {
						out = append(out, img.URI)
					}
				}
			}
		}
	}
	walk(d)
	return out
}

func TestYSortCanvasGroupClipChildrenAndBackBufferCopyParity(t *testing.T) {
	res := newHierarchyFeatureResolver(t)

	t.Run("CanvasGroup isolation and inner YSort", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version:       sceneformat.CurrentVersion,
			VirtualWidth:  200,
			VirtualHeight: 200,
			Layers: []sceneformat.LayerDoc{
				{
					Name:  "world",
					YSort: true,
					Objects: []sceneformat.ObjectDoc{
						{
							ID:          "cg",
							X:           10,
							Y:           10,
							YSort:       true,
							YSortOrigin: 0, // outer baseline = 10
							CanvasGroup: &sceneformat.CanvasGroupDoc{},
							Children: []sceneformat.ObjectDoc{
								{
									ID:          "cg_high",
									X:           0,
									Y:           0,
									YSortOrigin: 80, // inner baseline 90
									Sprite:      &sceneformat.SpriteRef{Atlas: "sheet", Frame: "b"},
								},
								{
									ID:          "cg_low",
									X:           0,
									Y:           0,
									YSortOrigin: 5, // inner baseline 15
									Sprite:      &sceneformat.SpriteRef{Atlas: "sheet", Frame: "a"},
								},
							},
						},
						{
							// Outside CanvasGroup at baseline 40 -> must draw AFTER entire CanvasGroup (baseline 10),
							// even though cg_high has baseline 90 inside the CanvasGroup!
							ID:          "outside",
							X:           10,
							Y:           10,
							YSortOrigin: 30, // baseline 40
							Sprite:      &sceneformat.SpriteRef{Atlas: "sheet", Frame: "c"},
						},
					},
				},
			},
		}
		built, err := sceneformat.Build(doc, res)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		d := core.NewDrawing(nil)
		built.Draw(d)
		// Expected draw order: cg_low(a) -> cg_high(b) [inside cg] -> outside(c).
		gotDraw := extractDrawnImageOrderDeep(d)
		wantDraw := []string{"a", "b", "c"}
		if !slices.Equal(gotDraw, wantDraw) {
			t.Fatalf("CanvasGroup YSort draw order = %v, want %v", gotDraw, wantDraw)
		}
		hits := built.HitTestAll(15, 15)
		var gotHits []string
		for _, h := range hits {
			gotHits = append(gotHits, h.ID)
		}
		wantHits := []string{"outside", "cg_high", "cg_low"}
		if !slices.Equal(gotHits, wantHits) {
			t.Fatalf("CanvasGroup YSort HitTestAll = %v, want %v", gotHits, wantHits)
		}
	})

	t.Run("ClipChildren andDraw inner YSort", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version:       sceneformat.CurrentVersion,
			VirtualWidth:  200,
			VirtualHeight: 200,
			Layers: []sceneformat.LayerDoc{
				{
					Name:  "world",
					YSort: true,
					Objects: []sceneformat.ObjectDoc{
						{
							ID:           "clip_parent",
							X:            10,
							Y:            10,
							YSort:        true,
							YSortOrigin:  50, // parent draws behind clipped children regardless of origin!
							ClipChildren: sceneformat.ClipChildrenAndDraw,
							Sprite:       &sceneformat.SpriteRef{Atlas: "sheet", Frame: "a"},
							Children: []sceneformat.ObjectDoc{
								{
									ID:          "clip_high",
									X:           0,
									Y:           0,
									YSortOrigin: 80,
									Sprite:      &sceneformat.SpriteRef{Atlas: "sheet", Frame: "c"},
								},
								{
									ID:          "clip_low",
									X:           0,
									Y:           0,
									YSortOrigin: 5,
									Sprite:      &sceneformat.SpriteRef{Atlas: "sheet", Frame: "b"},
								},
							},
						},
					},
				},
			},
		}
		built, err := sceneformat.Build(doc, res)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		d := core.NewDrawing(nil)
		built.Draw(d)
		gotDraw := extractDrawnImageOrderDeep(d)
		// Expected draw order: clip_parent(a) -> clip_low(b) -> clip_high(c).
		wantDraw := []string{"a", "b", "c"}
		if !slices.Equal(gotDraw, wantDraw) {
			t.Fatalf("ClipChildren YSort draw order = %v, want %v", gotDraw, wantDraw)
		}
		hits := built.HitTestAll(15, 15)
		var gotHits []string
		for _, h := range hits {
			gotHits = append(gotHits, h.ID)
		}
		wantHits := []string{"clip_high", "clip_low", "clip_parent"}
		if !slices.Equal(gotHits, wantHits) {
			t.Fatalf("ClipChildren YSort HitTestAll = %v, want %v", gotHits, wantHits)
		}
	})

	t.Run("BackBufferCopy splits at YSorted position", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version:       sceneformat.CurrentVersion,
			VirtualWidth:  200,
			VirtualHeight: 200,
			Layers: []sceneformat.LayerDoc{
				{
					Name:  "world",
					YSort: true,
					Objects: []sceneformat.ObjectDoc{
						// Document order has "after" FIRST, "bbc" SECOND, "before" THIRD;
						// Y-sort order must be: before(y=10) -> bbc(y=30) -> after(y=50)!
						{
							ID:     "after",
							X:      10,
							Y:      50,
							Sprite: &sceneformat.SpriteRef{Atlas: "sheet", Frame: "b"},
						},
						{
							ID:             "bbc",
							X:              10,
							Y:              30,
							BackBufferCopy: &sceneformat.BackBufferCopyDoc{Mode: sceneformat.BackBufferCopyViewport},
						},
						{
							ID:     "before",
							X:      10,
							Y:      10,
							Sprite: &sceneformat.SpriteRef{Atlas: "sheet", Frame: "a"},
						},
					},
				},
			},
		}
		built, err := sceneformat.Build(doc, res)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		var captured []string
		built.Object("bbc").OnBackBufferCapture = func(img core.ImageSource, _ core.Bounds) {
			if img.Offscreen != nil && img.Offscreen.Drawing != nil {
				captured = extractDrawnImageOrderDeep(img.Offscreen.Drawing)
			}
		}
		d := core.NewDrawing(nil)
		built.Draw(d)
		// Snapshot taken at bbc (y=30) must contain ONLY before(a, y=10), NOT after(b, y=50)!
		if !slices.Equal(captured, []string{"a"}) {
			t.Fatalf("BackBufferCopy YSort captured = %v, want [a]", captured)
		}
		fullOrder := extractDrawnImageOrderDeep(d)
		if !slices.Equal(fullOrder, []string{"a", "b"}) {
			t.Fatalf("BackBufferCopy YSort full draw order = %v, want [a b]", fullOrder)
		}
	})
}

func TestRemoteTransform2DNonUniformParentAndPhysicsSyncAndValidation(t *testing.T) {
	// 1. Non-uniformly scaled dst.Parent (2, 1) with src rotated pi/2 and scaled (3, 5).
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:       "src",
						X:        40,
						Y:        60,
						Rotation: float32(math.Pi / 2),
						ScaleX:   sceneformat.Float32(3),
						ScaleY:   sceneformat.Float32(5),
						Components: map[string]any{
							sceneformat.RemoteTransform2DComponentName: map[string]any{
								"remotePath":           "dst",
								"useGlobalCoordinates": true,
							},
						},
					},
					{
						ID:     "dst_parent",
						X:      10,
						Y:      20,
						ScaleX: sceneformat.Float32(2),
						ScaleY: sceneformat.Float32(1),
						Children: []sceneformat.ObjectDoc{
							{
								ID: "dst",
								Components: map[string]any{
									"collider2d": map[string]any{"version": 1, "shape": "box", "width": 10.0, "height": 10.0},
									"body2d":     map[string]any{"version": 1, "kind": "static"},
								},
							},
						},
					},
				},
			},
		},
	}

	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	src := built.Object("src")
	dst := built.Object("dst")

	// dst.World must match src.World matrix element-for-element under non-uniform parent scale!
	assertNearF32(t, "dst.World.A", dst.World.A, src.World.A, 1e-3)
	assertNearF32(t, "dst.World.B", dst.World.B, src.World.B, 1e-3)
	assertNearF32(t, "dst.World.C", dst.World.C, src.World.C, 1e-3)
	assertNearF32(t, "dst.World.D", dst.World.D, src.World.D, 1e-3)
	assertNearF32(t, "dst.World.Tx", dst.World.Tx, src.World.Tx, 1e-3)
	assertNearF32(t, "dst.World.Ty", dst.World.Ty, src.World.Ty, 1e-3)

	// Moving src + Sync must also move dst's 2D physics collider!
	src.Doc.X, src.Doc.Y = 120, 90
	src.Sync()
	hit, ok := ps.World2D.RaycastFirst(core.Point{X: 100, Y: 90}, core.Point{X: 140, Y: 90}, physics.QueryBodies)
	if !ok || hit.Body != ps.Bodies2D["dst"] {
		t.Fatalf("expected raycast to hit remote-driven dst collider at (120, 90), got ok=%v hit=%+v", ok, hit)
	}

	// 2. Parse (no registry) and ParseWith (with RemoteTransform2D registry) must both reject unknown remotePath.
	missingTargetYAML := `version: 4
layers:
  - name: world
    objects:
      - id: src
        components:
          remote_transform2d:
            remotePath: nonexistent_target
`
	if _, err := sceneformat.Parse([]byte(missingTargetYAML)); err == nil || !strings.Contains(err.Error(), "nonexistent_target") {
		t.Fatalf("Parse should reject unknown remotePath, got: %v", err)
	}
	if _, err := sceneformat.ParseWith([]byte(missingTargetYAML), sceneformat.ParseOptions{Components: sceneformat.RemoteTransform2DComponentRegistry()}); err == nil || !strings.Contains(err.Error(), "nonexistent_target") {
		t.Fatalf("ParseWith should reject unknown remotePath, got: %v", err)
	}
}

func TestTopLevelYSortDetachAndPrefabZAsRelativeAndDocWalkers(t *testing.T) {
	res := newHierarchyFeatureResolver(t)

	// 1. TopLevel child under non-YSort parent in YSort: true layer detaches from parent baseline.
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  200,
		VirtualHeight: 200,
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "world",
				YSort: true,
				Objects: []sceneformat.ObjectDoc{
					{
						ID:     "parent",
						X:      10,
						Y:      10, // baseline 10
						YSort:  false,
						Sprite: &sceneformat.SpriteRef{Atlas: "sheet", Frame: "a"},
						Children: []sceneformat.ObjectDoc{
							{
								ID:          "top_child",
								X:           10,
								Y:           10,
								YSortOrigin: 80, // baseline 90 (detached via TopLevel!)
								TopLevel:    true,
								Sprite:      &sceneformat.SpriteRef{Atlas: "sheet", Frame: "c"},
							},
						},
					},
					{
						ID:          "middle",
						X:           10,
						Y:           10,
						YSortOrigin: 40, // baseline 50
						Sprite:      &sceneformat.SpriteRef{Atlas: "sheet", Frame: "b"},
					},
				},
			},
		},
	}
	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	d := core.NewDrawing(nil)
	built.Draw(d)
	gotDraw := extractDrawnImageOrder(d)
	if !slices.Equal(gotDraw, []string{"a", "b", "c"}) {
		t.Fatalf("TopLevel YSort detach draw order = %v, want [a b c]", gotDraw)
	}
	hits := built.HitTestAll(15, 15)
	var gotHits []string
	for _, h := range hits {
		gotHits = append(gotHits, h.ID)
	}
	if !slices.Equal(gotHits, []string{"top_child", "middle", "parent"}) {
		t.Fatalf("TopLevel YSort detach HitTestAll = %v, want [top_child middle parent]", gotHits)
	}

	// 2. Instantiate & InstancePool propagate parent WorldZ into zAsRelative prefab children.
	hostDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "mount", Z: 10},
				},
			},
		},
	}
	host, err := sceneformat.Build(hostDoc, res)
	if err != nil {
		t.Fatalf("Build host: %v", err)
	}
	prefab := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:          "badge",
						Z:           3,
						ZAsRelative: true,
						Sprite:      &sceneformat.SpriteRef{Atlas: "sheet", Frame: "a"},
					},
				},
			},
		},
	}
	inst, err := host.Instantiate(prefab, res, sceneformat.InstanceOptions{
		Layer:  "world",
		Parent: "mount",
		Prefix: "p1",
	})
	if err != nil {
		t.Fatalf("Instantiate under mount: %v", err)
	}
	if got := inst.Root.Children[0].WorldZ; got != 13 {
		t.Fatalf("Instantiated zAsRelative child WorldZ = %d, want 13", got)
	}
	pool, err := host.NewInstancePool(prefab, res, sceneformat.InstanceOptions{
		Layer:  "world",
		Parent: "mount",
	})
	if err != nil {
		t.Fatalf("NewInstancePool under mount: %v", err)
	}
	pInst, err := pool.Spawn(0, 0)
	if err != nil {
		t.Fatalf("pool.Spawn: %v", err)
	}
	if got := pInst.Root.Children[0].WorldZ; got != 13 {
		t.Fatalf("Pooled zAsRelative child WorldZ = %d, want 13", got)
	}

	// 3. Doc-level 2D walker (ExtractSoundZones2D) respects ObjectDoc.TopLevel.
	szDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "p",
						X:  500,
						Y:  500,
						Children: []sceneformat.ObjectDoc{
							{
								ID:       "zone",
								X:        15,
								Y:        25,
								TopLevel: true,
								SoundZone: &sceneformat.SoundZoneDoc{
									Bus:    "cave",
									Radius: 50,
								},
							},
						},
					},
				},
			},
		},
	}
	zones := sceneformat.ExtractSoundZones2D(szDoc)
	if len(zones) != 1 {
		t.Fatalf("ExtractSoundZones2D len = %d, want 1", len(zones))
	}
	cz, ok := zones[0].Shape.(sound.CircleZone)
	if !ok {
		t.Fatalf("expected CircleZone, got %T", zones[0].Shape)
	}
	assertNearF32(t, "TopLevel SoundZone X", cz.Center.X, 15, 1e-4)
	assertNearF32(t, "TopLevel SoundZone Y", cz.Center.Y, 25, 1e-4)

	// 4. Multi-YSort tilemap [YSort1, NonYSortMid, YSort2] keeps NonYSortMid between YSort1 and YSort2.
	tmDoc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  64,
		VirtualHeight: 64,
		Layers:        []sceneformat.LayerDoc{{Name: "world", YSort: true}},
	}
	tmBuilt, err := sceneformat.Build(tmDoc, res)
	if err != nil {
		t.Fatalf("Build tmDoc: %v", err)
	}
	ts1 := tilemap.NewGridTileset(1, core.ImageSource{URI: "ysort1.png"}, 16, 16, 1, 1)
	tsMid := tilemap.NewGridTileset(2, core.ImageSource{URI: "mid.png"}, 16, 16, 1, 1)
	ts2 := tilemap.NewGridTileset(3, core.ImageSource{URI: "ysort2.png"}, 16, 16, 1, 1)
	m := tilemap.New(1, 1, 16, 16, ts1, tsMid, ts2)
	l1 := tilemap.NewTileLayer("y1", 1, 1, []uint32{1})
	l1.YSort = true
	lMid := tilemap.NewTileLayer("mid", 1, 1, []uint32{2})
	l2 := tilemap.NewTileLayer("y2", 1, 1, []uint32{3})
	l2.YSort = true
	m.Layers = append(m.Layers, l1, lMid, l2)
	tmBuilt.Layer("world").Map = m

	td := core.NewDrawing(nil)
	tmBuilt.Draw(td)
	gotTileOrder := extractDrawnImageOrderDeep(td)
	wantTileOrder := []string{"ysort1.png", "mid.png", "ysort2.png"}
	if !slices.Equal(gotTileOrder, wantTileOrder) {
		t.Fatalf("multi-YSort tilemap order = %v, want %v", gotTileOrder, wantTileOrder)
	}
}

// Keep math2d import used if needed for future checks.
var _ = math2d.V2
