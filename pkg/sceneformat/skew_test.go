package sceneformat_test

import (
	"image"
	"image/color"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func solidSkewAtlas(w, h int, c color.RGBA) *sprite.Atlas {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return &sprite.Atlas{
		Image: core.ImageSource{
			Pixels: img,
			Size:   core.Size{Width: core.Points(w), Height: core.Points(h)},
		},
		Frames: map[string]sprite.Frame{
			"box": {Name: "box", W: float32(w), H: float32(h), Width: float32(w), Height: float32(h)},
		},
	}
}

func TestSkewYAMLRoundTripValidationOverrideMergeAndSpawn(t *testing.T) {
	const src = `version: 2
layers:
  - name: main
    objects:
      - id: banner
        x: 20
        "y": 10
        rotation: 0.2
        scaleX: 1.5
        scaleY: 2
        skewX: 0.35
        skewY: -0.15
        sprite:
          atlas: ui
          frame: box
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	obj := doc.Layers[0].Objects[0]
	if obj.SkewX != 0.35 || obj.SkewY != -0.15 {
		t.Fatalf("parsed skew = (%v, %v), want (0.35, -0.15)", obj.SkewX, obj.SkewY)
	}

	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	doc2, err := sceneformat.Parse(encoded)
	if err != nil {
		t.Fatalf("Parse(Encode): %v", err)
	}
	encoded2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode second pass: %v", err)
	}
	if string(encoded) != string(encoded2) {
		t.Fatalf("non-deterministic YAML round-trip:\n--- pass 1 ---\n%s\n--- pass 2 ---\n%s", encoded, encoded2)
	}

	// Reject NaN/Inf skewX and skewY on both ObjectDoc and ObjectOverride.
	for _, badVal := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		badDoc := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name:    "main",
				Objects: []sceneformat.ObjectDoc{{ID: "a", SkewX: badVal}},
			}},
		}
		if err := sceneformat.Validate(badDoc); err == nil {
			t.Fatalf("Validate accepted non-finite skewX=%v", badVal)
		}
		badDoc.Layers[0].Objects[0] = sceneformat.ObjectDoc{ID: "a", SkewY: badVal}
		if err := sceneformat.Validate(badDoc); err == nil {
			t.Fatalf("Validate accepted non-finite skewY=%v", badVal)
		}
		badOv := &sceneformat.SceneDoc{
			Version:  2,
			Inherits: "base.yaml",
			Overrides: map[string]sceneformat.ObjectOverride{
				"a": {SkewX: sceneformat.Float32(badVal)},
			},
		}
		if err := sceneformat.Validate(badOv); err == nil {
			t.Fatalf("Validate accepted non-finite override skewX=%v", badVal)
		}
	}

	// Resolve with ObjectOverride replacing skewX / skewY.
	files := map[string]string{
		"child.yaml": `version: 2
layers:
  - name: main
    objects:
      - id: s
        skewX: 0.1
        sprite: {atlas: ui, frame: box}
`,
	}
	instSrc := `version: 2
layers:
  - name: main
    objects:
      - id: inst
        scaleX: 2
        scene: child.yaml
        overrides:
          s:
            rotation: 0.5
            skewX: 0.4
            skewY: -0.2
`
	instDoc, err := sceneformat.Parse([]byte(instSrc))
	if err != nil {
		t.Fatalf("Parse instSrc: %v", err)
	}
	resolved, err := sceneformat.Resolve(instDoc, newMemScenes(files))
	if err != nil {
		t.Fatalf("Resolve sheared instance with skew override: %v", err)
	}
	gotChild := resolved.Layers[0].Objects[0].Children[0]
	if gotChild.SkewX != 0.4 || gotChild.SkewY != -0.2 {
		t.Fatalf("resolved child skew = (%v, %v), want (0.4, -0.2)", gotChild.SkewX, gotChild.SkewY)
	}

	// Merge propagates non-conflicting skewX/skewY edits cleanly.
	ours := cloneDoc(t, doc)
	theirs := cloneDoc(t, doc)
	ours.Layers[0].Objects[0].SkewX = 0.6
	theirs.Layers[0].Objects[0].SkewY = 0.25
	merged, err := sceneformat.Merge(doc, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(merged.Conflicts) != 0 {
		t.Fatalf("Merge conflicts = %+v, want none", merged.Conflicts)
	}
	mObj := merged.Doc.Layers[0].Objects[0]
	if mObj.SkewX != 0.6 || mObj.SkewY != 0.25 {
		t.Fatalf("merged skew = (%v, %v), want (0.6, 0.25)", mObj.SkewX, mObj.SkewY)
	}

	// SpawnEntities copies SkewX/SkewY into entities.Transform2D.
	w := entities.NewWorld()
	spawned, err := sceneformat.SpawnEntities(doc, w)
	if err != nil {
		t.Fatalf("SpawnEntities: %v", err)
	}
	loc, ok := w.Hierarchy2D().Local(spawned["banner"])
	if !ok || loc.SkewX != 0.35 || loc.SkewY != -0.15 {
		t.Fatalf("spawned Transform2D = (%+v, %v), want Skew=(0.35, -0.15)", loc, ok)
	}
}

func TestShearedChildSpriteBuildRenderHitTestInstantiateAndSync(t *testing.T) {
	red := color.RGBA{R: 255, G: 0, B: 0, A: 255}
	atlas := solidSkewAtlas(16, 16, red)
	resolver := sceneformat.AtlasMap{"ui": atlas}

	// Non-uniformly scaled parent with a rotated child sprite -> sheared world transform.
	doc := &sceneformat.SceneDoc{
		Version:       2,
		VirtualWidth:  120,
		VirtualHeight: 80,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:     "parent",
				X:      40,
				Y:      30,
				ScaleX: sceneformat.Float32(2),
				ScaleY: sceneformat.Float32(1),
				Children: []sceneformat.ObjectDoc{{
					ID:       "child",
					Rotation: float32(math.Pi / 4),
					OriginX:  8,
					OriginY:  8,
					Sprite:   &sceneformat.SpriteRef{Atlas: "ui", Frame: "box"},
				}},
			}},
		}},
	}

	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build sheared child sprite: %v", err)
	}
	bo := built.Object("child")
	wantWorld := math2d.Translate(40, 30).Mul(math2d.Scale(2, 1)).Mul(math2d.Rotate(float32(math.Pi / 4)))
	if !bo.World.ApproxEqual(wantWorld, 1e-4) {
		t.Fatalf("bo.World = %+v, want %+v", bo.World, wantWorld)
	}
	wantSpriteTransform := wantWorld.Mul(math2d.Translate(-8, -8))
	if got := bo.Sprite.Transform(); !got.ApproxEqual(wantSpriteTransform, 1e-4) {
		t.Fatalf("Sprite.Transform() = %+v, want %+v", got, wantSpriteTransform)
	}

	// Render with softraster and verify pixel-exact coverage of the sheared diamond.
	var d core.Drawing
	built.Draw(&d)
	img := softraster.RenderOps(120, 80, &d, softraster.Options{})

	// Center (40, 30) is local (8, 8) -> inside.
	if got := img.RGBAAt(40, 30); got != red {
		t.Fatalf("center pixel (40, 30) = %v, want red", got)
	}
	// Right tip: local (16, 0) -> offset (8, -8) rotated 45° is (8*sqrt2, 0) scaled (2, 1) -> (40 + 22.63, 30).
	// So (58, 30) is well inside the stretched sheared diamond, while (40, 44) (distance 14 in Y, > 11.31) is outside!
	if got := img.RGBAAt(58, 30); got != red {
		t.Fatalf("stretched right interior pixel (58, 30) = %v, want red", got)
	}
	if got := img.RGBAAt(40, 44); got.A != 0 {
		t.Fatalf("outside bottom pixel (40, 44) = %v, want transparent", got)
	}

	// BuiltScene.HitTest matches the exact sheared parallelogram.
	if hit := built.HitTest(58, 30); hit == nil || hit.ID != "child" {
		t.Fatalf("HitTest(58, 30) = %v, want child", hit)
	}
	if hit := built.HitTest(40, 44); hit != nil {
		t.Fatalf("HitTest(40, 44) = %+v, want nil", hit)
	}

	// Instantiate a rotated sprite prefab under the non-uniformly scaled parent.
	prefab := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "p",
			Objects: []sceneformat.ObjectDoc{{
				ID:       "sub",
				X:        5,
				Rotation: 0.6,
				SkewX:    0.2,
				Sprite:   &sceneformat.SpriteRef{Atlas: "ui", Frame: "box"},
			}},
		}},
	}
	spawned, err := built.Instantiate(prefab, resolver, sceneformat.InstanceOptions{Layer: "main", Parent: "parent"})
	if err != nil {
		t.Fatalf("Instantiate sheared sprite: %v", err)
	}
	sub := spawned.Root.Children[0]
	wantSubWorld := spawned.Root.World.Mul(sub.Doc.LocalTransform())
	if !sub.World.ApproxEqual(wantSubWorld, 1e-4) {
		t.Fatalf("instantiated sub.World = %+v, want %+v", sub.World, wantSubWorld)
	}
	if got := sub.Sprite.Transform(); !got.ApproxEqual(wantSubWorld, 1e-4) {
		t.Fatalf("instantiated sub.Sprite.Transform = %+v, want %+v", got, wantSubWorld)
	}

	// Mutating skew and calling Sync updates both World and Sprite.Transform.
	sub.Doc.SkewY = -0.35
	if !sub.Sync() {
		t.Fatal("sub.Sync() returned false")
	}
	wantSubWorld2 := spawned.Root.World.Mul(sub.Doc.LocalTransform())
	if got := sub.Sprite.Transform(); !got.ApproxEqual(wantSubWorld2, 1e-4) {
		t.Fatalf("after Sync sub.Sprite.Transform = %+v, want %+v", got, wantSubWorld2)
	}
}

func TestShearedSkeletalRigBuildsDrawsHitTestsAndSyncs(t *testing.T) {
	blue := color.RGBA{R: 0, G: 80, B: 255, A: 255}
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetRGBA(x, y, blue)
		}
	}
	atlas := &sprite.Atlas{
		Image: core.ImageSource{
			Pixels: img,
			Size:   core.Size{Width: 16, Height: 16},
		},
		Frames: map[string]sprite.Frame{
			"arm":     {X: 0, Y: 0, W: 8, H: 12, Width: 8, Height: 12},
			"arm_alt": {X: 8, Y: 0, W: 8, H: 12, Width: 8, Height: 12},
		},
	}

	sceneYAML := `version: 3
virtualWidth: 120
virtualHeight: 80
layers:
  - name: actors
    objects:
      - id: stretch_parent
        x: 50
        "y": 40
        scaleX: 2.5
        scaleY: 1
        children:
          - id: rig_child
            rotation: 0.5
            components:
              skeletal:
                version: 1
                rig: rigs/hero.skel.yaml
                atlas: hero
`
	doc, err := sceneformat.ParseWith([]byte(sceneYAML), sceneformat.ParseOptions{
		Components: sceneformat.SkeletalComponentRegistry(),
	})
	if err != nil {
		t.Fatalf("ParseWith sheared skeleton: %v", err)
	}
	assets := sceneformat.FSAssets{
		FS: fstest.MapFS{
			"rigs/hero.skel.yaml": &fstest.MapFile{Data: []byte(testRigYAML)},
		},
		Atlases: sceneformat.AtlasMap{"hero": atlas},
	}
	built, err := sceneformat.Build(doc, assets)
	if err != nil {
		t.Fatalf("Build sheared skeleton: %v", err)
	}
	rigBO := built.Object("rig_child")
	if rigBO == nil || rigBO.Skeleton == nil {
		t.Fatal("rig_child skeleton not built")
	}

	// Render sheared skeleton and confirm non-empty pixels land at the transformed arm slot.
	var d core.Drawing
	built.Draw(&d)
	rendered := softraster.RenderOps(120, 80, &d, softraster.Options{})

	// Local arm slot sits at bone (4, -10) with origin (2, 2) and size (8, 12): center is (6, -6).
	armCenterWorld := rigBO.World.TransformPoint(math2d.V2(6, -6))
	px, py := int(math.Round(float64(armCenterWorld.X))), int(math.Round(float64(armCenterWorld.Y)))
	if got := rendered.RGBAAt(px, py); got != blue {
		t.Fatalf("sheared skeleton arm pixel (%d, %d) = %v, want blue %v", px, py, got, blue)
	}

	// HitTest hits the transformed arm center and misses far away.
	if hit := built.HitTest(armCenterWorld.X, armCenterWorld.Y); hit == nil || hit.ID != "rig_child" {
		t.Fatalf("HitTest sheared skeleton at (%v, %v) = %v, want rig_child", armCenterWorld.X, armCenterWorld.Y, hit)
	}
	if hit := built.HitTest(5, 5); hit != nil {
		t.Fatalf("HitTest(5, 5) = %+v, want nil", hit)
	}

	// Mutating parent scale and syncing keeps returning true.
	parentBO := built.Object("stretch_parent")
	parentBO.Doc.SkewX = 0.25
	if !parentBO.Sync() {
		t.Fatal("Sync on sheared skeletal parent returned false")
	}
}

func TestShearedTilingSpriteAndSkewedGraphics2DParity(t *testing.T) {
	green := color.RGBA{R: 0, G: 220, B: 0, A: 255}
	atlas := solidSkewAtlas(8, 8, green)

	// 1. Sheared TilingSprite child under a non-uniformly scaled parent.
	tilingYAML := `version: 3
virtualWidth: 120
virtualHeight: 80
layers:
  - name: main
    objects:
      - id: parent
        x: 40
        "y": 30
        scaleX: 2
        scaleY: 1
        children:
          - id: tile_child
            rotation: 0.7853982
            originX: 8
            originY: 8
            components:
              tiling_sprite:
                version: 1
                atlas: ui
                frame: box
                width: 16
                height: 16
`
	tDoc, err := sceneformat.ParseWith([]byte(tilingYAML), sceneformat.ParseOptions{
		Components: sceneformat.SpriteComponentRegistry(),
	})
	if err != nil {
		t.Fatalf("ParseWith sheared tiling_sprite: %v", err)
	}
	tBuilt, err := sceneformat.Build(tDoc, sceneformat.AtlasMap{"ui": atlas})
	if err != nil {
		t.Fatalf("Build sheared tiling_sprite: %v", err)
	}
	var td core.Drawing
	tBuilt.Draw(&td)
	tImg := softraster.RenderOps(120, 80, &td, softraster.Options{})
	if got := tImg.RGBAAt(58, 30); got != green {
		t.Fatalf("sheared tiling_sprite pixel (58, 30) = %v, want green %v", got, green)
	}
	if got := tImg.RGBAAt(40, 44); got.A != 0 {
		t.Fatalf("sheared tiling_sprite outside pixel (40, 44) = %v, want transparent", got)
	}
	if hit := tBuilt.HitTest(58, 30); hit == nil || hit.ID != "tile_child" {
		t.Fatalf("HitTest sheared tiling_sprite (58, 30) = %v, want tile_child", hit)
	}
	if hit := tBuilt.HitTest(40, 44); hit != nil {
		t.Fatalf("HitTest sheared tiling_sprite (40, 44) = %v, want nil", hit)
	}
	tBuilt.Object("parent").Doc.SkewX = 0.2
	if !tBuilt.Object("parent").Sync() {
		t.Fatal("Sync sheared tiling_sprite parent returned false")
	}

	// 2. Top-level skewed Graphics2D matches sprite.Graphics{SkewX, SkewY} pixel-for-pixel and in HitTest.
	gfxYAML := `version: 3
virtualWidth: 100
virtualHeight: 80
layers:
  - name: main
    objects:
      - id: shape
        x: 30
        "y": 20
        originX: 5
        originY: 4
        rotation: 0.25
        scaleX: 1.5
        scaleY: 2
        skewX: 0.4
        skewY: -0.2
        graphics2d:
          shapes:
            - kind: rect
              width: 20
              height: 10
              fill: {color: "#00ff00"}
`
	gDoc, err := sceneformat.Parse([]byte(gfxYAML))
	if err != nil {
		t.Fatalf("Parse skewed graphics2d: %v", err)
	}
	gBuilt, err := sceneformat.Build(gDoc, nil)
	if err != nil {
		t.Fatalf("Build skewed graphics2d: %v", err)
	}
	var sceneD core.Drawing
	gBuilt.Draw(&sceneD)
	sceneImg := softraster.RenderOps(100, 80, &sceneD, softraster.Options{})

	direct := sprite.NewGraphics()
	direct.Rect(0, 0, 20, 10).Fill(core.RGB(0x00ff00))
	direct.X, direct.Y = 30, 20
	direct.OriginX, direct.OriginY = 5, 4
	direct.Rotation = 0.25
	direct.ScaleX, direct.ScaleY = 1.5, 2
	direct.SkewX, direct.SkewY = 0.4, -0.2
	var directD core.Drawing
	direct.Draw(&directD)
	directImg := softraster.RenderOps(100, 80, &directD, softraster.Options{})

	if len(sceneImg.Pix) != len(directImg.Pix) {
		t.Fatalf("image length mismatch")
	}
	for i := range sceneImg.Pix {
		if sceneImg.Pix[i] != directImg.Pix[i] {
			t.Fatalf("sceneformat skewed graphics2d diverged from sprite.Graphics at byte %d: got %d, want %d", i, sceneImg.Pix[i], directImg.Pix[i])
		}
	}
	inside := direct.Transform().TransformPoint(math2d.V2(10, 5))
	if hit := gBuilt.HitTest(inside.X, inside.Y); hit == nil || hit.ID != "shape" {
		t.Fatalf("HitTest skewed graphics2d at (%v, %v) = %v, want shape", inside.X, inside.Y, hit)
	}
	if hit := gBuilt.HitTest(2, 2); hit != nil {
		t.Fatalf("HitTest skewed graphics2d (2, 2) = %v, want nil", hit)
	}
	gBuilt.Object("shape").Doc.SkewX = -0.3
	if !gBuilt.Object("shape").Sync() {
		t.Fatal("Sync skewed graphics2d returned false")
	}
}

func TestInstancePoolSpawnCopiesSkewToECSAndPhysicsColliderUnderShearedParent(t *testing.T) {
	atlas := solidSkewAtlas(16, 16, color.RGBA{R: 255, G: 0, B: 0, A: 255})
	resolver := sceneformat.AtlasMap{"ui": atlas}

	// 1. InstancePool.Spawn copies SkewX/SkewY onto ECS entities.Transform2D and WorldTransform2D.
	hostDoc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:     "anchor",
				X:      20,
				Y:      10,
				ScaleX: sceneformat.Float32(2),
				ScaleY: sceneformat.Float32(1),
			}},
		}},
	}
	built, err := sceneformat.Build(hostDoc, resolver)
	if err != nil {
		t.Fatalf("Build host: %v", err)
	}
	w := entities.NewWorld()
	if _, err := sceneformat.SpawnEntities(hostDoc, w); err != nil {
		t.Fatalf("SpawnEntities host: %v", err)
	}
	prefab := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "p",
			Objects: []sceneformat.ObjectDoc{{
				ID:       "bullet",
				X:        5,
				Rotation: 0.4,
				SkewX:    0.3,
				SkewY:    -0.1,
				Sprite:   &sceneformat.SpriteRef{Atlas: "ui", Frame: "box"},
			}},
		}},
	}
	pool, err := built.NewInstancePool(prefab, resolver, sceneformat.InstanceOptions{
		Layer:  "main",
		Parent: "anchor",
		World:  w,
	})
	if err != nil {
		t.Fatalf("NewInstancePool: %v", err)
	}
	inst, err := pool.Spawn(0, 0)
	if err != nil {
		t.Fatalf("pool.Spawn: %v", err)
	}
	bulletObj := inst.Root.Children[0]
	bulletEnt, ok := inst.Entities[bulletObj.ID]
	if !ok {
		t.Fatalf("pooled entity missing for %q", bulletObj.ID)
	}
	h := w.Hierarchy2D()
	loc, ok := h.Local(bulletEnt)
	if !ok || loc.SkewX != 0.3 || loc.SkewY != -0.1 {
		t.Fatalf("pooled ECS local Transform2D = (%+v, %v), want Skew=(0.3, -0.1)", loc, ok)
	}
	h.Sync()
	wt, ok := h.WorldTransform(bulletEnt)
	if !ok {
		t.Fatal("pooled ECS WorldTransform missing")
	}
	wantWorld := bulletObj.World
	wantMat := [6]float32{wantWorld.A, wantWorld.B, wantWorld.C, wantWorld.D, wantWorld.Tx, wantWorld.Ty}
	for i := range wantMat {
		if !(math.Abs(float64(wt.Matrix[i]-wantMat[i])) <= 1e-3) {
			t.Fatalf("pooled ECS WorldTransform.Matrix = %v, want %v", wt.Matrix, wantMat)
		}
	}

	// 2. collider2d and trigger2d under a non-uniformly scaled rotated parent use world transform, not local fallback.
	physYAML := `version: 3
layers:
  - name: main
    objects:
      - id: parent
        x: 100
        "y": 50
        scaleX: 2
        scaleY: 1
        children:
          - id: box_col
            x: 10
            "y": 4
            rotation: 0.5
            components:
              collider2d:
                version: 1
                shape: box
                width: 10
                height: 10
          - id: trig_zone
            x: -5
            "y": 8
            rotation: 0.5
            components:
              trigger2d:
                version: 1
                shape: circle
                radius: 6
`
	pDoc, err := sceneformat.ParseWith([]byte(physYAML), sceneformat.ParseOptions{
		Components: sceneformat.PhysicsComponentRegistry(),
	})
	if err != nil {
		t.Fatalf("ParseWith physics sheared: %v", err)
	}
	pBuilt, err := sceneformat.Build(pDoc, nil)
	if err != nil {
		t.Fatalf("Build physics sheared: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(pBuilt, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics sheared: %v", err)
	}
	// parent(100, 50, scaleX=2, scaleY=1) * child(10, 4) -> world (120, 54) (local fallback would have put it at (10, 4)!).
	colBody := ps.Bodies2D["box_col"]
	if colBody == nil {
		t.Fatal("box_col physics body not built")
	}
	cx, cy := colBody.Shape.Centroid()
	if !(math.Abs(float64(cx-120)) <= 0.5) || !(math.Abs(float64(cy-54)) <= 0.5) {
		t.Fatalf("sheared collider2d world centroid = (%v, %v), want ~(120, 54)", cx, cy)
	}
	// parent(100, 50, scaleX=2, scaleY=1) * trigger(-5, 8) -> world (90, 58).
	trig := ps.Triggers2D["trig_zone"]
	if trig == nil {
		t.Fatal("trig_zone physics trigger not built")
	}
	tx, ty := trig.Shape.Centroid()
	if !(math.Abs(float64(tx-90)) <= 0.5) || !(math.Abs(float64(ty-58)) <= 0.5) {
		t.Fatalf("sheared trigger2d world centroid = (%v, %v), want ~(90, 58)", tx, ty)
	}

	// 3. BuiltScene.HitTest rejects near-singular skew (SkewX = pi/2) and zero-scale sprites cleanly.
	singDoc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "sing", X: 20, Y: 20, SkewX: float32(math.Pi / 2), Sprite: &sceneformat.SpriteRef{Atlas: "ui", Frame: "box"}},
				{ID: "zero", X: 20, Y: 20, ScaleX: sceneformat.Float32(0), Sprite: &sceneformat.SpriteRef{Atlas: "ui", Frame: "box"}},
			},
		}},
	}
	singBuilt, err := sceneformat.Build(singDoc, resolver)
	if err != nil {
		t.Fatalf("Build singular/zero sprite: %v", err)
	}
	if hit := singBuilt.HitTest(20, 20); hit != nil {
		t.Fatalf("HitTest on singular/zero-scale sprites = %v, want nil", hit.ID)
	}

	// 4. Scene parameters bind skewX and skewY.
	paramYAML := `version: 2
parameters:
  - name: leanX
    type: float
    default: 0.25
    bind:
      - {object: hero, field: skewX}
  - name: leanY
    type: float
    default: -0.1
    bind:
      - {object: hero, field: skewY}
layers:
  - name: main
    objects:
      - id: hero
`
	paramDoc, err := sceneformat.Parse([]byte(paramYAML))
	if err != nil {
		t.Fatalf("Parse skew parameters: %v", err)
	}
	resolvedParam, err := sceneformat.Resolve(paramDoc, nil)
	if err != nil {
		t.Fatalf("Resolve skew parameters: %v", err)
	}
	hero := resolvedParam.Layers[0].Objects[0]
	if hero.SkewX != 0.25 || hero.SkewY != -0.1 {
		t.Fatalf("parameter-bound hero skew = (%v, %v), want (0.25, -0.1)", hero.SkewX, hero.SkewY)
	}
}
