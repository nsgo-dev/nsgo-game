package tileshape_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap/tileshape"
	"github.com/nsgo-dev/nsgo/core"
)

func TestPhysicsLayerViewsEndToEnd(t *testing.T) {
	const (
		layerWorld  = physics.LayerMask(1 << 0)
		layerPlayer = physics.LayerMask(1 << 1)
		layerEnemy  = physics.LayerMask(1 << 2)
		layerFence  = physics.LayerMask(1 << 3)
	)
	yamlSrc := `# yaml-language-server: $schema=https://nsgo.games/schemas/tileset.v2.json
version: 2
name: level
tileWidth: 16
tileHeight: 16
image: tiles/level.png
columns: 4
tileCount: 8
physicsLayers:
  - name: world
    layer: [world]
    mask: [player, enemy]
    material: materials/stone.physics.yaml
  - name: fence
    layer: [fence]
    mask: [enemy]
tiles:
  - id: 0
    solid: true
    physics:
      world:
        shapes: [{kind: rect, width: 16, height: 16}]
  - id: 1
    physics:
      world:
        shapes: [{kind: rect, width: 16, height: 16}]
        velocityX: 60
        material: materials/conveyor.physics.yaml
  - id: 2
    physics:
      world:
        shapes: [{kind: rect, width: 16, height: 16}]
        material: materials/ice.physics.yaml
  - id: 3
    physics:
      fence:
        shapes: [{kind: rect, width: 16, height: 16}]
`
	doc, err := tilemap.ParseTileset([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("ParseTileset: %v", err)
	}
	layerBits := map[string]physics.LayerMask{
		"world":  layerWorld,
		"player": layerPlayer,
		"enemy":  layerEnemy,
		"fence":  layerFence,
	}
	mats := map[string]tilemap.TileMaterial{
		"materials/stone.physics.yaml":    {Friction: 0.9, HasFriction: true},
		"materials/conveyor.physics.yaml": {Friction: 0.8, HasFriction: true},
		"materials/ice.physics.yaml":      {Friction: 0.01, HasFriction: true},
	}

	m := tilemap.New(30, 8, 16, 16)
	if _, err := m.AddTilesetDoc(doc, 1, tilemap.TilesetAssets{
		LayerMask: func(names []string) (physics.LayerMask, error) {
			var out physics.LayerMask
			for _, n := range names {
				out |= layerBits[n]
			}
			return out, nil
		},
		PhysicsMaterial: func(path string) (tilemap.TileMaterial, error) {
			return mats[path], nil
		},
	}); err != nil {
		t.Fatalf("AddTilesetDoc: %v", err)
	}

	// Row 5 (Y=80): cols 0..9 conveyor (GID 2), cols 10..19 ice (GID 3), cols 20..29 stone (GID 1).
	// Row 4 (Y=64): col 4 enemy-only fence (GID 4).
	data := make([]uint32, 30*8)
	for col := 0; col < 10; col++ {
		data[5*30+col] = 2
	}
	for col := 10; col < 20; col++ {
		data[5*30+col] = 3
	}
	for col := 20; col < 30; col++ {
		data[5*30+col] = 1
	}
	data[4*30+4] = 4 // enemy-only fence at X=64..80
	m.Layers = append(m.Layers, tilemap.NewTileLayer("main", 30, 8, data))

	views := tileshape.NewPhysicsLayers(m, tileshape.Options{})
	if len(views) != 2 || views[0].PhysicsLayer() != "world" || views[1].PhysicsLayer() != "fence" {
		t.Fatalf("NewPhysicsLayers = %v", views)
	}
	worldView, fenceView := views[0], views[1]

	// Check TileLayers and TileSurfaceAt on views.
	wl, wm := worldView.TileLayers()
	if wl != layerWorld || wm != (layerPlayer|layerEnemy) {
		t.Fatalf("worldView.TileLayers = (%v, %v)", wl, wm)
	}
	fl, fm := fenceView.TileLayers()
	if fl != layerFence || fm != layerEnemy {
		t.Fatalf("fenceView.TileLayers = (%v, %v)", fl, fm)
	}
	if s := worldView.TileSurfaceAt(1, 5); s.VelocityX != 60 || s.Material != "materials/conveyor.physics.yaml" {
		t.Fatalf("conveyor TileSurfaceAt = %+v", s)
	}
	if s := worldView.TileSurfaceAt(12, 5); !s.HasFriction || s.Friction != 0.01 || s.Material != "materials/ice.physics.yaml" {
		t.Fatalf("ice TileSurfaceAt = %+v", s)
	}
	if s := worldView.TileSurfaceAt(22, 5); !s.HasFriction || s.Friction != 0.9 || s.Material != "materials/stone.physics.yaml" {
		t.Fatalf("stone TileSurfaceAt = %+v", s)
	}

	// Default implicit view (PhysicsLayer == "") still sees tile 0's solid: true.
	defaultView := tileshape.New(m, tileshape.Options{})
	if defaultView.TileFlagsAt(22, 5)&physics.TileSolid == 0 {
		t.Fatalf("default view should still see TileSolid on tile 0")
	}
	if defaultView.TileFlagsAt(4, 4)&physics.TileSolid != 0 {
		t.Fatalf("default view should not see fence-only tile 3 as solid")
	}

	// Test MoveAndSlideWith across both physics layers: player rides conveyor right through enemy-only fence, enemy stops at fence!
	const dt = time.Second / 60
	pw := &physics.World{TileLayers: []physics.TileGrid{worldView, fenceView}}
	player := physics.NewBoxBody(32, 68, 12, 12)
	player.Layer = layerPlayer
	player.Mask = layerWorld | layerFence
	enemy := physics.NewBoxBody(32, 68, 12, 12)
	enemy.Layer = layerEnemy
	enemy.Mask = layerWorld | layerFence
	pw.Add(player, enemy)

	for range 90 { // 1.5s -> 90px
		player.VX, player.VY = 0, 120
		res := pw.MoveAndSlideWith(player, dt, physics.MoveOptions{})
		if !res.OnFloor {
			t.Fatalf("player lost floor at X=%v", player.Shape.Box.X)
		}
		enemy.VX, enemy.VY = 0, 120
		pw.MoveAndSlideWith(enemy, dt, physics.MoveOptions{})
	}
	if !(player.Shape.Box.X > 80) {
		t.Fatalf("player should ride conveyor past enemy-only fence X=80, got X=%v", player.Shape.Box.X)
	}
	if !(math.Abs(float64(enemy.Shape.Box.Right()-64)) <= 0.1) {
		t.Fatalf("enemy should stop at fence X=64, got right=%v", enemy.Shape.Box.Right())
	}

	// Test RigidWorld with StaticRigidBodies from both physics layers:
	// - conveyor box moves right
	// - ice box slides much farther than stone box
	rw := &physics.RigidWorld{GravityY: 600}
	rw.AddBody(worldView.StaticRigidBodies()...)
	rw.AddBody(fenceView.StaticRigidBodies()...)

	convBox := physics.NewRigidBox(24, 73, 12, 12, 1)
	convBox.Layer = layerPlayer
	convBox.Friction = 0.8

	iceBox := physics.NewRigidBox(176, 73, 12, 12, 1)
	iceBox.Layer = layerPlayer
	iceBox.Friction = 0.8
	iceBox.VX = 120

	stoneBox := physics.NewRigidBox(336, 73, 12, 12, 1)
	stoneBox.Layer = layerPlayer
	stoneBox.Friction = 0.8
	stoneBox.VX = 120

	rw.AddBody(convBox, iceBox, stoneBox)
	for range 60 {
		rw.Step(dt)
	}
	if !(convBox.X >= 60) {
		t.Fatalf("rigid box on conveyor StaticRigidBodies should ride right, got X=%v (VX=%v)", convBox.X, convBox.VX)
	}
	iceTravel := iceBox.X - 176
	stoneTravel := stoneBox.X - 336
	if !(iceTravel > stoneTravel*1.8) {
		t.Fatalf("ice StaticRigidBodies box should slide much farther than stone: ice=%v stone=%v", iceTravel, stoneTravel)
	}
}

func TestIsometricStaggeredAndHexCollisionOutlines(t *testing.T) {
	t.Run("isometric 2x2 diamond block removes shared edges", func(t *testing.T) {
		m := tilemap.New(4, 4, 32, 16)
		m.Orientation = tilemap.OrientationIsometric
		m.SetFlags(1, tilemap.TileSolid)
		data := make([]uint32, 16)
		data[0*4+0] = 1
		data[0*4+1] = 1
		data[1*4+0] = 1
		data[1*4+1] = 1
		m.Layers = append(m.Layers, tilemap.NewTileLayer("iso", 4, 4, data))

		v := tileshape.New(m, tileshape.Options{})
		outline := v.Outline()
		// A 2x2 block of isometric diamonds merges its 4 shared internal edges and collinear outer edges into a single 4-edge diamond!
		if len(outline) != 4 {
			t.Fatalf("iso 2x2 outline = %d segments, want 4: %+v", len(outline), outline)
		}
		if occ := v.Occluders(); len(occ) != 1 || len(occ[0].Segments) != 4 {
			t.Fatalf("iso 2x2 occluders = %+v, want 1 occluder with 4 segments", occ)
		}
		if slopes := v.Slopes(); len(slopes) == 0 {
			t.Fatalf("iso 2x2 slopes should be non-empty")
		}
		shapes := v.StaticShapes()
		if len(shapes) == 0 {
			t.Fatalf("iso 2x2 StaticShapes empty")
		}
		for _, s := range shapes {
			if s.Kind != physics.ShapePolygon {
				t.Fatalf("iso static shape kind = %v, want ShapePolygon", s.Kind)
			}
		}
		// AppendStaticShapesIn near the 2x2 block finds shapes.
		near := v.AppendStaticShapesIn(nil, core.Bounds{
			Origin: core.Point{X: -16, Y: 0},
			Size:   core.Size{Width: 64, Height: 48},
		})
		if len(near) == 0 {
			t.Fatalf("iso AppendStaticShapesIn returned no shapes")
		}
	})

	t.Run("staggered diamond pair removes shared edge", func(t *testing.T) {
		for _, axis := range []tilemap.StaggerAxis{tilemap.StaggerY, tilemap.StaggerX} {
			m := tilemap.New(4, 4, 32, 16)
			m.Orientation = tilemap.OrientationStaggered
			m.StaggerAxis = axis
			m.StaggerIndex = tilemap.StaggerOdd
			m.SetFlags(1, tilemap.TileSolid)
			data := make([]uint32, 16)
			data[0*4+0] = 1
			if axis == tilemap.StaggerY {
				data[1*4+0] = 1 // shares bottom-right edge with (0,0)
			} else {
				data[0*4+1] = 1 // shares bottom-right edge with (0,0)
			}
			m.Layers = append(m.Layers, tilemap.NewTileLayer("stag", 4, 4, data))
			v := tileshape.New(m, tileshape.Options{})
			outline := v.Outline()
			// Two touching diamonds share 1 interior edge, and two pairs of outer edges are collinear -> 4 merged outer edges!
			if len(outline) != 4 {
				t.Fatalf("staggered axis=%v outline = %d segments, want 4: %+v", axis, len(outline), outline)
			}
			if len(v.StaticShapes()) == 0 {
				t.Fatalf("staggered axis=%v StaticShapes empty", axis)
			}
		}
	})

	t.Run("hexagonal pointy-top and flat-top outlines and rigid collision", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			axis tilemap.StaggerAxis
			side float32
		}{
			{"pointy_default", tilemap.StaggerY, 0},
			{"flat_custom", tilemap.StaggerX, 16},
		} {
			t.Run(tc.name, func(t *testing.T) {
				m := tilemap.New(4, 4, 32, 32)
				m.Orientation = tilemap.OrientationHexagonal
				m.StaggerAxis = tc.axis
				m.StaggerIndex = tilemap.StaggerOdd
				m.HexSideLength = tc.side
				m.SetFlags(1, tilemap.TileSolid)

				// Single hex: 6 edges, 1 6-vertex convex polygon.
				data := make([]uint32, 16)
				data[1*4+1] = 1
				m.Layers = append(m.Layers, tilemap.NewTileLayer("hex", 4, 4, data))
				v := tileshape.New(m, tileshape.Options{})
				if got := len(v.Outline()); got != 6 {
					t.Fatalf("single hex outline = %d edges, want 6", got)
				}
				shapes := v.StaticShapes()
				if len(shapes) != 1 || shapes[0].Kind != physics.ShapePolygon || shapes[0].Polygon.Count != 6 {
					t.Fatalf("single hex StaticShapes = %+v, want 1 6-vertex Polygon", shapes)
				}

				// Add an adjacent hex neighbor: shared edge removed -> 6 + 6 - 2 = 10 edges!
				nbrs := m.HexNeighbors(1, 1)
				m.SetTile(0, nbrs[0][0], nbrs[0][1], 1)
				if got := len(v.Outline()); got != 10 {
					t.Fatalf("two adjacent hexes outline = %d edges, want 10: %+v", got, v.Outline())
				}
				if occ := v.Occluders(); len(occ) != 1 || len(occ[0].Segments) != 10 {
					t.Fatalf("two adjacent hexes occluders = %+v, want 10 segments", occ)
				}

				// Verify RigidWorld collision against hex StaticRigidBodies!
				rw := &physics.RigidWorld{GravityY: 600}
				rw.AddBody(v.StaticRigidBodies()...)
				center := m.TileToWorld(1, 1)
				ball := physics.NewRigidCircle(float32(center.X), float32(center.Y)-32, 6, 1)
				rw.AddBody(ball)
				for range 60 {
					rw.Step(time.Second / 60)
				}
				// Ball should rest on top of the hex instead of falling past its center.
				if !(ball.Y < float32(center.Y)) {
					t.Fatalf("ball fell through hex collider: ball.Y=%v hexCenter.Y=%v", ball.Y, center.Y)
				}
			})
		}
	})

	t.Run("hex stagger even, oversized HexSideLength, and negative bounds", func(t *testing.T) {
		m := tilemap.New(4, 4, 32, 32)
		m.Orientation = tilemap.OrientationHexagonal
		m.StaggerAxis = tilemap.StaggerY
		m.StaggerIndex = tilemap.StaggerEven
		m.HexSideLength = 64 // exceeds tileHeight=32; clamped cleanly without self-intersection
		m.Origin = core.Point{X: -64, Y: -64}
		m.SetFlags(1, tilemap.TileSolid)
		data := make([]uint32, 16)
		data[1*4+1] = 1
		m.Layers = append(m.Layers, tilemap.NewTileLayer("hex", 4, 4, data))

		v := tileshape.New(m, tileshape.Options{})
		if shapes := v.StaticShapes(); len(shapes) == 0 {
			t.Fatalf("expected valid static shape for clamped HexSideLength")
		}
		// Negative size bounds should yield no shapes.
		if got := v.AppendStaticShapesIn(nil, core.Bounds{
			Origin: core.Point{X: -64, Y: -64},
			Size:   core.Size{Width: -10, Height: 64},
		}); len(got) != 0 {
			t.Fatalf("negative-width bounds returned %d shapes, want 0", len(got))
		}
		// Valid bounds around negative Origin finds the tile.
		center := m.TileToWorld(1, 1)
		if got := v.AppendStaticShapesIn(nil, core.Bounds{
			Origin: core.Point{X: center.X - 32, Y: center.Y - 32},
			Size:   core.Size{Width: 64, Height: 64},
		}); len(got) == 0 {
			t.Fatalf("expected shapes around negative-origin hex center %v", center)
		}
	})
}
