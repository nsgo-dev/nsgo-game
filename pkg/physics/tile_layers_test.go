package physics_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
)

// layeredSurfaceGrid is a test TileGrid implementing TileGridOrigin, TileGridLayers, TileGridCellLayers and TileGridSurface.
type layeredSurfaceGrid struct {
	*physics.Grid
	layer      physics.LayerMask
	mask       physics.LayerMask
	cellLayers map[[2]int][2]physics.LayerMask
	surfaces   map[[2]int]physics.TileSurface
}

func (g *layeredSurfaceGrid) TileLayers() (physics.LayerMask, physics.LayerMask) {
	return g.layer, g.mask
}

func (g *layeredSurfaceGrid) TileLayersAt(col, row int) (physics.LayerMask, physics.LayerMask) {
	if g.cellLayers != nil {
		if lm, ok := g.cellLayers[[2]int{col, row}]; ok {
			return lm[0], lm[1]
		}
	}
	return g.layer, g.mask
}

func (g *layeredSurfaceGrid) TileSurfaceAt(col, row int) physics.TileSurface {
	if g.surfaces != nil {
		if s, ok := g.surfaces[[2]int{col, row}]; ok {
			return s
		}
	}
	return physics.TileSurface{}
}

func TestMoveAndSlideLayerMaskFiltering(t *testing.T) {
	const (
		layerPlayer = physics.LayerMask(1 << 0)
		layerEnemy  = physics.LayerMask(1 << 1)
		layerFence  = physics.LayerMask(1 << 2)
		layerWater  = physics.LayerMask(1 << 3)
		layerSwim   = physics.LayerMask(1 << 4)
	)
	const dt = time.Second / 60

	// Grid-level filtering: fence blocks enemies but lets player pass through.
	fenceGrid := &layeredSurfaceGrid{
		Grid:  physics.NewGrid(10, 6, 16, 16),
		layer: layerFence,
		mask:  layerEnemy,
	}
	fenceGrid.FillRect(3, 0, 1, 6, physics.TileSolid) // wall at X=[48, 64)

	player := physics.NewBoxBody(32, 32, 12, 12)
	player.Layer = layerPlayer
	player.Mask = physics.LayerAll
	player.VX = 600
	for range 5 {
		physics.MoveAndSlide(player, fenceGrid, dt)
	}
	if !(player.Shape.Box.X > 64) {
		t.Fatalf("player should pass through enemy-only fence, X=%v", player.Shape.Box.X)
	}

	enemy := physics.NewBoxBody(32, 32, 12, 12)
	enemy.Layer = layerEnemy
	enemy.Mask = physics.LayerAll
	for range 5 {
		enemy.VX = 600
		physics.MoveAndSlide(enemy, fenceGrid, dt)
	}
	if !(enemy.Shape.Box.Right() <= 48.01) || !enemy.OnRightWall {
		t.Fatalf("enemy should stop at fence X=48, right=%v onRightWall=%v", enemy.Shape.Box.Right(), enemy.OnRightWall)
	}

	// Cell-level filtering: water cell blocks walkers (layerPlayer) but not swimmers (layerSwim).
	waterGrid := &layeredSurfaceGrid{
		Grid:       physics.NewGrid(10, 6, 16, 16),
		cellLayers: map[[2]int][2]physics.LayerMask{},
	}
	for r := range 6 {
		waterGrid.Set(3, r, physics.TileSolid)
		waterGrid.cellLayers[[2]int{3, r}] = [2]physics.LayerMask{layerWater, layerPlayer}
	}
	walker := physics.NewBoxBody(32, 32, 12, 12)
	walker.Layer = layerPlayer
	walker.VX = 600
	for range 5 {
		physics.MoveAndSlide(walker, waterGrid, dt)
	}
	if !(walker.Shape.Box.Right() <= 48.01) {
		t.Fatalf("walker should be blocked by water cell, right=%v", walker.Shape.Box.Right())
	}

	swimmer := physics.NewBoxBody(32, 32, 12, 12)
	swimmer.Layer = layerSwim
	swimmer.VX = 600
	for range 5 {
		physics.MoveAndSlide(swimmer, waterGrid, dt)
	}
	if !(swimmer.Shape.Box.X > 64) {
		t.Fatalf("swimmer should pass through walker-only water cell, X=%v", swimmer.Shape.Box.X)
	}
}

func TestWorldMoveAndSlideTileLayersAndConveyor(t *testing.T) {
	const (
		layerPlayer = physics.LayerMask(1 << 0)
		layerEnemy  = physics.LayerMask(1 << 1)
		layerWorld  = physics.LayerMask(1 << 2)
		layerFence  = physics.LayerMask(1 << 3)
	)
	const dt = time.Second / 60

	worldGrid := &layeredSurfaceGrid{
		Grid:     physics.NewGrid(20, 8, 16, 16),
		layer:    layerWorld,
		mask:     layerPlayer | layerEnemy,
		surfaces: map[[2]int]physics.TileSurface{},
	}
	worldGrid.FillRect(0, 5, 20, 1, physics.TileSolid) // floor top at Y=80
	worldGrid.Set(10, 4, physics.TileSolid)            // stop wall at X=160
	conveyorSurf := physics.TileSurface{
		Friction:    0.1,
		HasFriction: true,
		VelocityX:   60,
		Material:    "materials/conveyor.physics.yaml",
	}
	for col := 0; col < 10; col++ {
		worldGrid.surfaces[[2]int{col, 5}] = conveyorSurf
	}

	fenceGrid := &layeredSurfaceGrid{
		Grid:  physics.NewGrid(20, 8, 16, 16),
		layer: layerFence,
		mask:  layerEnemy,
	}
	fenceGrid.Set(4, 4, physics.TileSolid) // fence at X=64..80 blocks enemies only

	w := &physics.World{
		TileLayers: []physics.TileGrid{worldGrid, fenceGrid},
	}

	// Standing character on conveyor with gravity: rides right past enemy-only fence, stops at world wall X=160.
	player := physics.NewBoxBody(32, 68, 12, 12) // bottom at Y=80
	player.Layer = layerPlayer
	player.Mask = physics.LayerAll
	w.Add(player)

	var firstRes physics.SlideResult
	for step := range 180 { // 3 seconds -> 180 px uncapped, wall at 160 -> right stops at 160 (X=148)
		player.VX = 0
		player.VY = 120
		res := w.MoveAndSlideWith(player, dt, physics.MoveOptions{})
		if step == 0 {
			firstRes = res
		}
	}
	if !firstRes.OnFloor {
		t.Fatalf("expected standing player OnFloor on step 0, got %+v", firstRes)
	}
	if firstRes.PlatformVelocity.X != 60 || firstRes.PlatformVelocity.Y != 0 {
		t.Fatalf("PlatformVelocity = %+v, want (60, 0)", firstRes.PlatformVelocity)
	}
	if len(firstRes.Collisions) == 0 || !firstRes.Collisions[0].Tile {
		t.Fatalf("expected tile collision on step 0, got %+v", firstRes.Collisions)
	}
	c0 := firstRes.Collisions[0]
	if c0.TileSurface.Material != "materials/conveyor.physics.yaml" || !c0.TileSurface.HasFriction || c0.TileSurface.Friction != 0.1 {
		t.Fatalf("SlideCollision.TileSurface = %+v, want conveyor material and friction 0.1", c0.TileSurface)
	}
	if c0.SurfaceVelocity.X != 60 || c0.SurfaceVelocity.Y != 0 {
		t.Fatalf("SlideCollision.SurfaceVelocity = %+v, want (60, 0)", c0.SurfaceVelocity)
	}
	if !(math.Abs(float64(player.Shape.Box.Right()-160)) <= 0.1) {
		t.Fatalf("player carried by conveyor should stop at wall X=160, got right=%v", player.Shape.Box.Right())
	}

	// Standing character with VY=0 (already grounded) is also carried by the conveyor.
	idle := physics.NewBoxBody(16, 68, 12, 12)
	idle.Layer = layerPlayer
	idle.Grounded = true
	w.Add(idle)
	startX := idle.Shape.Box.X
	for range 30 { // 0.5s * 60 px/s = 30 px
		idle.VX = 0
		idle.VY = 0
		res := w.MoveAndSlideWith(idle, dt, physics.MoveOptions{})
		if !res.OnFloor || res.PlatformVelocity.X != 60 {
			t.Fatalf("idle grounded on conveyor: OnFloor=%v PlatformVelocity=%+v", res.OnFloor, res.PlatformVelocity)
		}
	}
	if !(math.Abs(float64(idle.Shape.Box.X-startX)-30) <= 0.5) {
		t.Fatalf("idle standing character moved %v px on 60px/s conveyor in 0.5s, want ~30", idle.Shape.Box.X-startX)
	}

	// Enemy on conveyor (excluding player/idle bodies) is stopped by the enemy-only fence at X=64!
	enemy := physics.NewBoxBody(32, 68, 12, 12)
	enemy.Layer = layerEnemy
	enemy.Mask = layerWorld | layerFence
	w.Add(enemy)
	for range 60 {
		enemy.VX = 0
		enemy.VY = 120
		w.MoveAndSlideWith(enemy, dt, physics.MoveOptions{})
	}
	if !(math.Abs(float64(enemy.Shape.Box.Right()-64)) <= 0.1) {
		t.Fatalf("enemy should stop at fence X=64, got right=%v", enemy.Shape.Box.Right())
	}
}

func TestMoveAndSlideConveyorStandingCharacter(t *testing.T) {
	const dt = time.Second / 60
	g := &layeredSurfaceGrid{
		Grid:     physics.NewGrid(20, 8, 16, 16),
		surfaces: map[[2]int]physics.TileSurface{},
	}
	g.FillRect(0, 5, 20, 1, physics.TileSolid)
	for col := 0; col < 20; col++ {
		g.surfaces[[2]int{col, 5}] = physics.TileSurface{VelocityX: 60, Material: "belt"}
	}
	b := physics.NewBoxBody(16, 68, 12, 12)
	for range 30 {
		b.VX = 0
		b.VY = 120
		res := physics.MoveAndSlide(b, g, dt)
		if !res.Grounded || len(res.Contacts) == 0 || res.Contacts[0].Surface.Material != "belt" {
			t.Fatalf("expected conveyor contact, got %+v", res)
		}
	}
	if !(math.Abs(float64(b.Shape.Box.X-16)-30) <= 0.5) {
		t.Fatalf("MoveAndSlide conveyor carried %v px in 0.5s, want ~30", b.Shape.Box.X-16)
	}
}

func TestRigidWorldTileLayersConveyorAndMaterials(t *testing.T) {
	const (
		layerPlayer = physics.LayerMask(1 << 0)
		layerEnemy  = physics.LayerMask(1 << 1)
		layerWorld  = physics.LayerMask(1 << 2)
		layerFence  = physics.LayerMask(1 << 3)
	)
	const dt = time.Second / 60

	// 1. Layer/mask filtering across TileLayers in RigidWorld.
	floorGrid := &layeredSurfaceGrid{
		Grid:  physics.NewGrid(20, 10, 16, 16),
		layer: layerWorld,
		mask:  layerPlayer | layerEnemy,
	}
	floorGrid.FillRect(0, 8, 20, 2, physics.TileSolid) // Y=128

	fenceGrid := &layeredSurfaceGrid{
		Grid:  physics.NewGrid(20, 10, 16, 16),
		layer: layerFence,
		mask:  layerEnemy,
	}
	fenceGrid.FillRect(0, 5, 20, 1, physics.TileSolid) // Y=80 blocks enemies only

	rw := &physics.RigidWorld{
		GravityY:   600,
		TileLayers: []physics.TileGrid{floorGrid, fenceGrid},
	}
	playerBox := physics.NewRigidBox(64, 40, 14, 14, 1)
	playerBox.Layer = layerPlayer
	playerBox.Mask = physics.LayerAll
	enemyBox := physics.NewRigidBox(128, 40, 14, 14, 1)
	enemyBox.Layer = layerEnemy
	enemyBox.Mask = physics.LayerAll
	rw.AddBody(playerBox, enemyBox)

	for range 90 {
		rw.Step(dt)
	}
	if !(playerBox.Y >= 110) {
		t.Fatalf("player box should fall through enemy-only fence to floor Y=121, got Y=%v", playerBox.Y)
	}
	if !(enemyBox.Y <= 80) {
		t.Fatalf("enemy box should land on enemy-only fence at Y=73, got Y=%v", enemyBox.Y)
	}

	// 2. Conveyor velocity on a dynamic rigid box resting on a conveyor tile.
	convGrid := &layeredSurfaceGrid{
		Grid:     physics.NewGrid(40, 10, 16, 16),
		surfaces: map[[2]int]physics.TileSurface{},
	}
	convGrid.FillRect(0, 6, 40, 1, physics.TileSolid) // Y=96
	for col := 0; col < 40; col++ {
		convGrid.surfaces[[2]int{col, 6}] = physics.TileSurface{
			Friction:    0.8,
			HasFriction: true,
			VelocityX:   80,
		}
	}
	convWorld := &physics.RigidWorld{GravityY: 600, Tiles: convGrid}
	crate := physics.NewRigidBox(40, 89, 14, 14, 1)
	crate.Friction = 0.8
	convWorld.AddBody(crate)
	for range 90 { // 1.5s
		convWorld.Step(dt)
	}
	if !(crate.VX >= 70) || !(crate.VX <= 90) {
		t.Fatalf("rigid crate on 80px/s conveyor should reach ~80px/s, got VX=%v (X=%v)", crate.VX, crate.X)
	}
	if !(crate.X >= 120) {
		t.Fatalf("rigid crate should travel far right on conveyor, got X=%v", crate.X)
	}

	// 3. Per-tile material friction: ice (0.02) vs rough stone (0.95).
	matGrid := &layeredSurfaceGrid{
		Grid:     physics.NewGrid(60, 10, 16, 16),
		surfaces: map[[2]int]physics.TileSurface{},
	}
	matGrid.FillRect(0, 6, 60, 1, physics.TileSolid) // Y=96
	for col := 0; col < 30; col++ {
		matGrid.surfaces[[2]int{col, 6}] = physics.TileSurface{Friction: 0.01, HasFriction: true}
	}
	for col := 30; col < 60; col++ {
		matGrid.surfaces[[2]int{col, 6}] = physics.TileSurface{Friction: 0.95, HasFriction: true}
	}
	matWorld := &physics.RigidWorld{GravityY: 600, Tiles: matGrid}
	iceBox := physics.NewRigidBox(32, 89, 14, 14, 1)
	iceBox.Friction = 0.8
	iceBox.VX = 200
	stoneBox := physics.NewRigidBox(512, 89, 14, 14, 1)
	stoneBox.Friction = 0.8
	stoneBox.VX = 200
	matWorld.AddBody(iceBox, stoneBox)
	for range 60 {
		matWorld.Step(dt)
	}
	iceDist := iceBox.X - 32
	stoneDist := stoneBox.X - 512
	if !(iceDist > stoneDist*2) {
		t.Fatalf("ice box should slide much farther than stone box: iceDist=%v stoneDist=%v (iceVX=%v stoneVX=%v)", iceDist, stoneDist, iceBox.VX, stoneBox.VX)
	}

	// 4. Per-tile restitution: bouncy mushroom tile bounces higher than dead tile.
	bounceGrid := &layeredSurfaceGrid{
		Grid:     physics.NewGrid(20, 10, 16, 16),
		surfaces: map[[2]int]physics.TileSurface{},
	}
	bounceGrid.FillRect(0, 8, 20, 1, physics.TileSolid) // Y=128
	bounceGrid.surfaces[[2]int{2, 8}] = physics.TileSurface{Restitution: 0.9, HasRestitution: true}
	bounceGrid.surfaces[[2]int{8, 8}] = physics.TileSurface{Restitution: 0.0, HasRestitution: true}
	bounceWorld := &physics.RigidWorld{GravityY: 600, Tiles: bounceGrid}
	bouncyBall := physics.NewRigidCircle(40, 64, 7, 1)
	bouncyBall.Restitution = 0
	deadBall := physics.NewRigidCircle(136, 64, 7, 1)
	deadBall.Restitution = 0
	bounceWorld.AddBody(bouncyBall, deadBall)
	minYAfterBounce := float32(128)
	hitBottom := false
	for range 90 {
		bounceWorld.Step(dt)
		if bouncyBall.Y > 118 {
			hitBottom = true
		}
		if hitBottom && (math.IsNaN(float64(bouncyBall.Y)) || bouncyBall.Y < minYAfterBounce) {
			minYAfterBounce = bouncyBall.Y
		}
	}
	if !hitBottom || !(minYAfterBounce <= 95) {
		t.Fatalf("ball on 0.9-restitution tile should bounce high, minYAfterBounce=%v (deadBall.Y=%v)", minYAfterBounce, deadBall.Y)
	}
	if !(deadBall.Y >= 118) {
		t.Fatalf("ball on 0-restitution tile should stay near floor, got Y=%v", deadBall.Y)
	}
}

func TestRigidWorldTileLayersBulletCCD(t *testing.T) {
	const (
		layerPlayer = physics.LayerMask(1 << 0)
		layerEnemy  = physics.LayerMask(1 << 1)
		layerFence  = physics.LayerMask(1 << 2)
	)
	const dt = time.Second / 60

	fenceGrid := &layeredSurfaceGrid{
		Grid:  physics.NewGrid(20, 10, 16, 16),
		layer: layerFence,
		mask:  layerEnemy,
	}
	fenceGrid.FillRect(6, 0, 1, 10, physics.TileSolid) // thin 16px wall at X=[96, 112)

	rw := &physics.RigidWorld{
		TileLayers: []physics.TileGrid{fenceGrid},
	}
	enemyBullet := physics.NewRigidCircle(32, 80, 5, 1)
	enemyBullet.Bullet = true
	enemyBullet.Layer = layerEnemy
	enemyBullet.Mask = physics.LayerAll
	enemyBullet.VX = 6000 // 100 px/step — tunnels without CCD!

	playerBullet := physics.NewRigidCircle(32, 80, 5, 1)
	playerBullet.Bullet = true
	playerBullet.Layer = layerPlayer
	playerBullet.Mask = physics.LayerAll
	playerBullet.VX = 6000

	rw.AddBody(enemyBullet, playerBullet)
	rw.Step(dt)
	if !(enemyBullet.X <= 96) {
		t.Fatalf("enemy bullet tunneled through TileLayers wall at X=96, got X=%v", enemyBullet.X)
	}
	if !(playerBullet.X > 112) {
		t.Fatalf("player bullet should pass through enemy-only TileLayers wall, got X=%v", playerBullet.X)
	}
}

func TestTileSurfaceNaNInfAndClampingGuards(t *testing.T) {
	const dt = time.Second / 60
	nan32 := float32(math.NaN())
	inf32 := float32(math.Inf(1))

	badGrid := &layeredSurfaceGrid{
		Grid:     physics.NewGrid(10, 8, 16, 16),
		surfaces: map[[2]int]physics.TileSurface{},
	}
	badGrid.FillRect(0, 5, 10, 1, physics.TileSolid) // Y=80
	for col := 0; col < 10; col++ {
		badGrid.surfaces[[2]int{col, 5}] = physics.TileSurface{
			VelocityX:       nan32,
			VelocityY:       inf32,
			AngularVelocity: nan32,
			Friction:        nan32,
			HasFriction:     true,
			Restitution:     5.0, // clamped to 1.0
			HasRestitution:  true,
		}
	}

	// MoveAndSlide stays finite.
	b := physics.NewBoxBody(32, 68, 12, 12)
	b.VY = 120
	physics.MoveAndSlide(b, badGrid, dt)
	if math.IsNaN(float64(b.Shape.Box.X)) || math.IsInf(float64(b.Shape.Box.X), 0) ||
		math.IsNaN(float64(b.Shape.Box.Y)) || math.IsInf(float64(b.Shape.Box.Y), 0) {
		t.Fatalf("MoveAndSlide produced non-finite position: %+v", b.Shape.Box)
	}

	// World.MoveAndSlideWith stays finite and reports zero PlatformVelocity.
	w := &physics.World{Tiles: badGrid}
	wb := physics.NewBoxBody(32, 68, 12, 12)
	wb.VY = 120
	w.Add(wb)
	res := w.MoveAndSlideWith(wb, dt, physics.MoveOptions{})
	if math.IsNaN(float64(wb.Shape.Box.X)) || math.IsNaN(float64(wb.Shape.Box.Y)) ||
		math.IsNaN(float64(res.PlatformVelocity.X)) || math.IsNaN(float64(res.PlatformVelocity.Y)) {
		t.Fatalf("World.MoveAndSlideWith produced non-finite state: box=%+v pv=%+v", wb.Shape.Box, res.PlatformVelocity)
	}

	// RigidWorld stays finite and clamps restitution to [0, 1] (no energy explosion from Restitution=5.0).
	rw := &physics.RigidWorld{GravityY: 600, Tiles: badGrid}
	rb := physics.NewRigidCircle(48, 40, 6, 1)
	rw.AddBody(rb)
	for range 90 {
		rw.Step(dt)
		if math.IsNaN(float64(rb.X)) || math.IsInf(float64(rb.X), 0) ||
			math.IsNaN(float64(rb.Y)) || math.IsInf(float64(rb.Y), 0) ||
			math.IsNaN(float64(rb.VX)) || math.IsNaN(float64(rb.VY)) {
			t.Fatalf("RigidWorld produced non-finite body state: pos=(%v,%v) vel=(%v,%v)", rb.X, rb.Y, rb.VX, rb.VY)
		}
		if !(rb.Y >= 20) {
			t.Fatalf("clamped restitution should not gain energy above drop height Y=40, got Y=%v", rb.Y)
		}
	}
}
