package platformer_test

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/platformer"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

const dt60 = time.Second / 60

// invSqrt2 is each axis's share of a unit diagonal dash direction.
var invSqrt2 = float32(1 / math.Sqrt2)

// dropGrid has two one-way platforms, tops at Y=64 and Y=112, over a solid floor at Y=160.
func dropGrid() *physics.Grid {
	grid := physics.NewGrid(20, 12, 16, 16)
	grid.FillRect(0, 4, 10, 1, physics.TileOneWay)
	grid.FillRect(0, 7, 10, 1, physics.TileOneWay)
	grid.FillRect(0, 10, 20, 2, physics.TileSolid)
	return grid
}

// downJump is the default drop input: down held with a fresh jump press.
var downJump = platformer.Input{MoveY: 1, JumpPressed: true, JumpHeld: true}

// standOn returns a controller with cfg whose 12x16 body has settled on the surface at top in grid.
func standOn(t *testing.T, cfg platformer.Config, grid physics.TileGrid, top float32) *platformer.Controller {
	t.Helper()
	c := newController(t, cfg, 32, top-16)
	c.Step(platformer.Input{}, grid, nil, nil, dt60)
	if !c.Body.Grounded || !near(c.Body.Body.Bounds().Bottom(), top) {
		t.Fatalf("did not settle on Y=%v: grounded=%v bottom=%v", top, c.Body.Grounded, c.Body.Body.Bounds().Bottom())
	}
	return c
}

// sameResult reports whether a and b are equal apart from the contact lists in Move.
func sameResult(a, b platformer.StepResult) bool {
	am, bm := a.Move, b.Move
	return a.Jump == b.Jump && a.JumpCut == b.JumpCut && a.WallSliding == b.WallSliding && a.InputLocked == b.InputLocked && a.WallSide == b.WallSide &&
		a.DashStarted == b.DashStarted && a.Dashing == b.Dashing && a.DashDir == b.DashDir && a.DropStarted == b.DropStarted && a.Dropping == b.Dropping &&
		am.Grounded == bm.Grounded && am.OnWall == bm.OnWall && am.OnCeiling == bm.OnCeiling && am.OnLeftWall == bm.OnLeftWall && am.OnRightWall == bm.OnRightWall
}

// fallUntilGrounded steps c with no input until it lands, failing after limit steps.
func fallUntilGrounded(t *testing.T, c *platformer.Controller, grid physics.TileGrid, limit int) {
	t.Helper()
	for range limit {
		c.Step(platformer.Input{}, grid, nil, nil, dt60)
		if c.Body.Grounded {
			return
		}
	}
	t.Fatalf("did not land within %d steps: bottom=%v", limit, c.Body.Body.Bounds().Bottom())
}

func TestDropThroughOneWayTiles(t *testing.T) {
	grid := dropGrid()
	c := standOn(t, platformer.DefaultConfig(), grid, 64)

	r := c.Step(downJump, grid, nil, nil, dt60)
	if !r.DropStarted || !r.Dropping || r.Jump != platformer.JumpNone {
		t.Fatalf("down + jump on a one-way tile: %+v", r)
	}
	if !c.Body.Body.OneWayDrop || c.Body.Grounded || !(c.Body.Body.Bounds().Bottom() > 64) {
		t.Fatalf("drop did not leave the platform: oneWayDrop=%v grounded=%v bottom=%v", c.Body.Body.OneWayDrop, c.Body.Grounded, c.Body.Body.Bounds().Bottom())
	}
	if !(c.Body.Body.VY > 0) {
		t.Fatalf("drop step VY = %v, want falling", c.Body.Body.VY)
	}

	// The drop lasts until the body is a body height (16) below where it stood, so it lands on the next one-way platform down rather than falling through it too.
	for range 60 {
		bottom := c.Body.Body.Bounds().Bottom()
		r = c.Step(platformer.Input{}, grid, nil, nil, dt60)
		if r.Dropping != c.Body.Body.OneWayDrop {
			t.Fatalf("StepResult.Dropping=%v but Body.OneWayDrop=%v", r.Dropping, c.Body.Body.OneWayDrop)
		}
		if !(bottom >= 80) && !r.Dropping {
			t.Fatalf("drop ended at bottom %v, before falling clear of the platform", bottom)
		}
		if !(bottom < 80) && r.Dropping {
			t.Fatalf("drop still on at bottom %v, past the body's height below the platform", bottom)
		}
		if c.Body.Grounded {
			break
		}
	}
	if !c.Body.Grounded || !near(c.Body.Body.Bounds().Bottom(), 112) || c.Body.Body.OneWayDrop {
		t.Fatalf("after the drop: grounded=%v bottom=%v oneWayDrop=%v, want standing on the lower platform at 112", c.Body.Grounded, c.Body.Body.Bounds().Bottom(), c.Body.Body.OneWayDrop)
	}

	// Again from the lower platform, down to the solid floor.
	if r := c.Step(downJump, grid, nil, nil, dt60); !r.DropStarted {
		t.Fatalf("second drop: %+v", r)
	}
	fallUntilGrounded(t, c, grid, 60)
	if !near(c.Body.Body.Bounds().Bottom(), 160) || c.Body.Body.OneWayDrop {
		t.Fatalf("after the second drop: bottom=%v oneWayDrop=%v, want on the floor at 160", c.Body.Body.Bounds().Bottom(), c.Body.Body.OneWayDrop)
	}
}

// TestDropOnSolidGroundJumpsAsUsual checks that down + jump on ground that is not one-way jumps on the same step, leaving the body and the controller exactly as a plain jump does.
func TestDropOnSolidGroundJumpsAsUsual(t *testing.T) {
	grid := dropGrid()
	for _, tc := range []struct {
		name     string
		x, y     float32
		platform bool
	}{
		{"solid tile", 200, 144, false},
		{"solid moving platform", 210, 104, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Each controller rides its own copy of the platform, moved alike every step.
			var platsA, platsB []*physics.MovingPlatform
			if tc.platform {
				platsA = []*physics.MovingPlatform{{Body: physics.NewBoxBody(200, 120, 48, 8)}}
				platsB = []*physics.MovingPlatform{{Body: physics.NewBoxBody(200, 120, 48, 8)}}
			}
			a := newController(t, platformer.DefaultConfig(), tc.x, tc.y)
			b := newController(t, platformer.DefaultConfig(), tc.x, tc.y)
			for i := range 40 {
				if tc.platform {
					platsA[0].Move(0.5, 0)
					platsB[0].Move(0.5, 0)
				}
				inB := platformer.Input{Move: 0.5, JumpPressed: i == 3, JumpHeld: i >= 3 && i < 10}
				inA := inB
				inA.MoveY = 1
				if tc.platform && i == 3 && a.Body.Riding == nil {
					t.Fatal("not riding the platform before the jump")
				}
				rA := a.Step(inA, grid, nil, platsA, dt60)
				rB := b.Step(inB, grid, nil, platsB, dt60)
				if rA.DropStarted || rA.Dropping || a.Body.Body.OneWayDrop {
					t.Fatalf("step %d dropped on solid ground: %+v", i, rA)
				}
				if !sameResult(rA, rB) || a.Body.Body.Shape != b.Body.Body.Shape || a.Body.Body.VX != b.Body.Body.VX || a.Body.Body.VY != b.Body.Body.VY ||
					a.Body.Grounded != b.Body.Grounded || (a.Body.Riding == nil) != (b.Body.Riding == nil) || a.Snapshot() != b.Snapshot() {
					t.Fatalf("step %d diverged from a plain jump:\nA=%+v body=%+v snap=%+v\nB=%+v body=%+v snap=%+v", i, rA, a.Body.Body, a.Snapshot(), rB, b.Body.Body, b.Snapshot())
				}
				if i == 3 && rA.Jump != platformer.JumpGround {
					t.Fatalf("down + jump on %s: %v, want a ground jump", tc.name, rA.Jump)
				}
			}
		})
	}
}

func TestDropThroughInputs(t *testing.T) {
	grid := dropGrid()
	for _, tc := range []struct {
		name string
		mode platformer.DropInput
		in   platformer.Input
		drop bool
		jump platformer.JumpKind
	}{
		{"default down + jump", platformer.DropDownJump, downJump, true, platformer.JumpNone},
		{"default down-right + jump", platformer.DropDownJump, platformer.Input{Move: 1, MoveY: 1, JumpPressed: true, JumpHeld: true}, true, platformer.JumpNone},
		{"default down alone", platformer.DropDownJump, platformer.Input{MoveY: 1}, false, platformer.JumpNone},
		{"default jump leaning right, slightly down", platformer.DropDownJump, platformer.Input{Move: 1, MoveY: 0.3, JumpPressed: true, JumpHeld: true}, false, platformer.JumpGround},
		{"default jump holding up", platformer.DropDownJump, platformer.Input{MoveY: -1, JumpPressed: true, JumpHeld: true}, false, platformer.JumpGround},
		{"down alone", platformer.DropDown, platformer.Input{MoveY: 1}, true, platformer.JumpNone},
		{"down mode: jump wins", platformer.DropDown, downJump, false, platformer.JumpGround},
		{"none", platformer.DropNone, downJump, false, platformer.JumpGround},
		{"NaN axis", platformer.DropDownJump, platformer.Input{MoveY: float32(math.NaN()), JumpPressed: true}, false, platformer.JumpGround},
		{"axis beyond 1", platformer.DropDownJump, platformer.Input{MoveY: 5, JumpPressed: true}, true, platformer.JumpNone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := platformer.DefaultConfig()
			cfg.DropThrough = tc.mode
			c := standOn(t, cfg, grid, 64)
			r := c.Step(tc.in, grid, nil, nil, dt60)
			if r.DropStarted != tc.drop || r.Jump != tc.jump {
				t.Fatalf("DropStarted=%v Jump=%v, want %v and %v", r.DropStarted, r.Jump, tc.drop, tc.jump)
			}
			if tc.drop {
				return
			}
			// Without a drop the body stays on the platform, apart from a jump.
			for range 5 {
				c.Step(platformer.Input{MoveY: tc.in.MoveY}, grid, nil, nil, dt60)
			}
			if tc.jump == platformer.JumpNone && (!c.Body.Grounded || !near(c.Body.Body.Bounds().Bottom(), 64)) {
				t.Fatalf("left the platform without a drop: grounded=%v bottom=%v", c.Body.Grounded, c.Body.Body.Bounds().Bottom())
			}
			if c.Body.Body.OneWayDrop {
				t.Fatal("Body.OneWayDrop set without a drop")
			}
		})
	}
}

func TestDropThroughOneWayBodyAndPlatform(t *testing.T) {
	t.Run("StepWorld one-way body", func(t *testing.T) {
		grid := physics.NewGrid(20, 10, 16, 16)
		grid.FillRect(0, 8, 20, 2, physics.TileSolid) // floor top at Y=128
		w := &physics.World{Tiles: grid}
		owPlat := physics.NewBoxBody(24, 104, 40, 8)
		owPlat.OneWay = true
		w.Add(owPlat)
		c := newController(t, platformer.DefaultConfig(), 32, 80)
		w.Add(c.Body.Body)
		for range 30 {
			c.StepWorld(platformer.Input{}, w, nil, nil, dt60)
		}
		if !c.Body.Grounded || !near(c.Body.Body.Bounds().Bottom(), 104) {
			t.Fatalf("did not land on the one-way body: bottom=%v", c.Body.Body.Bounds().Bottom())
		}
		if r := c.StepWorld(downJump, w, nil, nil, dt60); !r.DropStarted || r.Jump != platformer.JumpNone {
			t.Fatalf("down + jump on a one-way body: %+v", r)
		}
		for range 30 {
			c.StepWorld(platformer.Input{}, w, nil, nil, dt60)
		}
		if !c.Body.Grounded || !near(c.Body.Body.Bounds().Bottom(), 128) || c.Body.Body.OneWayDrop {
			t.Fatalf("after the drop: grounded=%v bottom=%v oneWayDrop=%v", c.Body.Grounded, c.Body.Body.Bounds().Bottom(), c.Body.Body.OneWayDrop)
		}
	})

	t.Run("one-way moving platform", func(t *testing.T) {
		grid := dropGrid()
		plat := &physics.MovingPlatform{Body: physics.NewBoxBody(160, 96, 48, 8), OneWay: true}
		platforms := []*physics.MovingPlatform{plat}
		c := newController(t, platformer.DefaultConfig(), 170, 80)
		for range 5 {
			plat.Move(0, 0)
			c.Step(platformer.Input{}, grid, nil, platforms, dt60)
		}
		if !c.Body.Grounded || c.Body.Riding != plat {
			t.Fatalf("not riding the platform: grounded=%v riding=%v", c.Body.Grounded, c.Body.Riding)
		}
		plat.Move(0, 0)
		if r := c.Step(downJump, grid, nil, platforms, dt60); !r.DropStarted {
			t.Fatalf("down + jump on a one-way moving platform: %+v", r)
		}
		for range 60 {
			plat.Move(0, 0)
			c.Step(platformer.Input{}, grid, nil, platforms, dt60)
			if c.Body.Grounded {
				break
			}
		}
		if !near(c.Body.Body.Bounds().Bottom(), 160) || c.Body.Riding != nil || c.Body.Body.OneWayDrop {
			t.Fatalf("after the drop: bottom=%v riding=%v oneWayDrop=%v, want on the floor at 160", c.Body.Body.Bounds().Bottom(), c.Body.Riding, c.Body.Body.OneWayDrop)
		}
	})
}

func TestDropEndsWhenRisingAndOnReset(t *testing.T) {
	grid := dropGrid()
	cfg := platformer.DefaultConfig()
	cfg.AirJumps = 1

	c := standOn(t, cfg, grid, 64)
	if r := c.Step(downJump, grid, nil, nil, dt60); !r.DropStarted {
		t.Fatalf("drop: %+v", r)
	}
	// An air jump right after the drop rises back up through the platform; once rising, the drop is over and the platform catches the body again on the way down.
	if r := c.Step(platformer.Input{JumpPressed: true, JumpHeld: true}, grid, nil, nil, dt60); r.Jump != platformer.JumpAir {
		t.Fatalf("air jump during the drop: %+v", r)
	}
	if r := c.Step(platformer.Input{JumpHeld: true}, grid, nil, nil, dt60); r.Dropping || c.Body.Body.OneWayDrop {
		t.Fatalf("drop still on while rising: %+v oneWayDrop=%v", r, c.Body.Body.OneWayDrop)
	}
	fallUntilGrounded(t, c, grid, 120)
	if !near(c.Body.Body.Bounds().Bottom(), 64) {
		t.Fatalf("landed at %v, want back on the platform at 64", c.Body.Body.Bounds().Bottom())
	}

	if r := c.Step(downJump, grid, nil, nil, dt60); !r.DropStarted {
		t.Fatalf("second drop: %+v", r)
	}
	c.Reset()
	if c.Body.Body.OneWayDrop || c.Snapshot().Dropping {
		t.Fatalf("Reset kept the drop: oneWayDrop=%v snap=%+v", c.Body.Body.OneWayDrop, c.Snapshot())
	}
}

func TestDashDirections(t *testing.T) {
	diag := func(x, y float32) core.Point {
		return core.Point{X: core.Points(x * invSqrt2), Y: core.Points(y * invSqrt2)}
	}
	for _, tc := range []struct {
		dirs   platformer.DashDirections
		facing float32 // Move on a step before the dash, to set facing
		in     platformer.Input
		want   core.Point
	}{
		{platformer.DashHorizontal, 0, platformer.Input{Move: 1, MoveY: -1}, dashRight},
		{platformer.DashHorizontal, 0, platformer.Input{MoveY: 1}, dashRight},
		{platformer.DashHorizontal, -1, platformer.Input{MoveY: -1}, dashLeft},
		{platformer.DashEight, 0, platformer.Input{Move: 1, MoveY: -1}, diag(1, -1)},
		{platformer.DashEight, 0, platformer.Input{Move: -0.8, MoveY: 0.7}, diag(-1, 1)},
		{platformer.DashEight, 0, platformer.Input{Move: 0.3, MoveY: -1}, core.Point{Y: -1}},
		{platformer.DashEight, 0, platformer.Input{Move: -1, MoveY: 0.3}, dashLeft},
		{platformer.DashEight, 0, platformer.Input{MoveY: 1}, core.Point{Y: 1}},
		{platformer.DashEight, -1, platformer.Input{}, dashLeft},
		{platformer.DashEight, 0, platformer.Input{Move: float32(math.NaN()), MoveY: float32(math.NaN())}, dashRight},
		{platformer.DashFour, 0, platformer.Input{Move: 1, MoveY: -1}, dashRight},
		{platformer.DashFour, 0, platformer.Input{Move: 0.6, MoveY: -0.9}, core.Point{Y: -1}},
		{platformer.DashFour, 0, platformer.Input{Move: -0.9, MoveY: 0.6}, dashLeft},
		{platformer.DashFour, -1, platformer.Input{}, dashLeft},
	} {
		cfg := bare()
		cfg.DashSpeed = 300
		cfg.DashTime = 30 * time.Millisecond
		cfg.DashDirections = tc.dirs
		c := newController(t, cfg, 100, 100)
		if tc.facing != 0 {
			stepFree(c, platformer.Input{Move: tc.facing})
		}
		x0, y0 := c.Body.Body.Bounds().X, c.Body.Body.Bounds().Y
		in := tc.in
		in.DashPressed = true
		r := stepFree(c, in)
		if !r.DashStarted || !r.Dashing || r.DashDir != tc.want {
			t.Fatalf("%q dash with %+v: %+v, want DashDir %v", tc.dirs, tc.in, r, tc.want)
		}
		wantVX, wantVY := float32(tc.want.X)*cfg.DashSpeed, float32(tc.want.Y)*cfg.DashSpeed
		if !near(c.Body.Body.VX, wantVX) || !near(c.Body.Body.VY, wantVY) {
			t.Fatalf("%q dash with %+v: velocity (%v, %v), want (%v, %v)", tc.dirs, tc.in, c.Body.Body.VX, c.Body.Body.VY, wantVX, wantVY)
		}
		// The dash keeps its direction and speed for its whole duration, whatever the input does.
		for range 2 {
			if r := stepFree(c, platformer.Input{Move: -tc.in.Move, MoveY: -tc.in.MoveY}); !r.Dashing || r.DashDir != tc.want {
				t.Fatalf("%q mid-dash: %+v", tc.dirs, r)
			}
		}
		secs := float32(3 * step.Seconds())
		if dx, dy := c.Body.Body.Bounds().X-x0, c.Body.Body.Bounds().Y-y0; !near(dx, wantVX*secs) || !near(dy, wantVY*secs) {
			t.Fatalf("%q dash moved (%v, %v), want (%v, %v)", tc.dirs, dx, dy, wantVX*secs, wantVY*secs)
		}
	}
}

func TestVerticalDashExitAndSurfaces(t *testing.T) {
	t.Run("upward speed drops to jump speed", func(t *testing.T) {
		for _, jumpSpeed := range []float32{300, 0} {
			cfg := bare()
			cfg.JumpSpeed = jumpSpeed
			cfg.DashSpeed = 400
			cfg.DashTime = 20 * time.Millisecond
			cfg.DashDirections = platformer.DashEight
			c := newController(t, cfg, 0, 0)
			stepFree(c, platformer.Input{MoveY: -1, DashPressed: true})
			stepFree(c, platformer.Input{})
			if r := stepFree(c, platformer.Input{}); r.Dashing {
				t.Fatalf("jumpSpeed=%v: dash outlasted dash_time: %+v", jumpSpeed, r)
			}
			if c.Body.Body.VY != -jumpSpeed {
				t.Fatalf("jumpSpeed=%v: VY after an up dash = %v, want %v", jumpSpeed, c.Body.Body.VY, -jumpSpeed)
			}
		}
	})

	t.Run("down dash stops on the floor and up dash at the ceiling", func(t *testing.T) {
		grid := physics.NewGrid(10, 8, 16, 16)
		grid.FillRect(0, 0, 10, 1, physics.TileSolid) // ceiling bottom at Y=16
		grid.FillRect(0, 6, 10, 2, physics.TileSolid) // floor top at Y=96
		for _, tc := range []struct {
			moveY float32
			check func(b physics.Box) bool
		}{
			{1, func(b physics.Box) bool { return near(b.Bottom(), 96) }},
			{-1, func(b physics.Box) bool { return near(b.Y, 16) }},
		} {
			cfg := bare()
			cfg.DashSpeed = 400
			cfg.DashTime = time.Second
			cfg.DashDirections = platformer.DashFour
			c := newController(t, cfg, 40, 40)
			r := c.Step(platformer.Input{MoveY: tc.moveY, DashPressed: true}, grid, nil, nil, step)
			for i := 0; r.Dashing && i < 20; i++ {
				r = c.Step(platformer.Input{}, grid, nil, nil, step)
			}
			if r.Dashing || !tc.check(c.Body.Body.Bounds()) {
				t.Fatalf("moveY=%v: dashing=%v bounds=%+v, want stopped against the surface", tc.moveY, r.Dashing, c.Body.Body.Bounds())
			}
		}
	})
}

func TestControllerSnapshotDropAndDiagonalDash(t *testing.T) {
	grid := dropGrid()
	cfg := platformer.DefaultConfig()
	cfg.DashSpeed = 300
	cfg.DashTime = 150 * time.Millisecond
	cfg.DashDirections = platformer.DashEight

	// A horizontal dash keeps the snapshot as it was before vertical dashes and drops existed.
	h := standOn(t, platformer.DefaultConfig(), grid, 64)
	hcfg := h.Config()
	hcfg.DashSpeed, hcfg.DashTime = 300, 150*time.Millisecond
	if err := h.SetConfig(hcfg); err != nil {
		t.Fatal(err)
	}
	h.Step(platformer.Input{Move: 1, MoveY: -1, DashPressed: true}, grid, nil, nil, dt60)
	raw, err := yaml.Marshal(h.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"dashDirY", "dropping", "dropUntilY"} {
		if strings.Contains(string(raw), key) {
			t.Fatalf("horizontal dash snapshot has %s:\n%s", key, raw)
		}
	}

	for _, tc := range []struct {
		name  string
		start platformer.Input
	}{
		{"drop", downJump},
		{"diagonal dash", platformer.Input{Move: 1, MoveY: -1, DashPressed: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := standOn(t, cfg, grid, 64)
			a.Step(tc.start, grid, nil, nil, dt60)
			a.Step(platformer.Input{}, grid, nil, nil, dt60)
			snap := a.Snapshot()
			if tc.name == "drop" && (!snap.Dropping || !near(snap.DropUntilY, 80)) {
				t.Fatalf("mid-drop snapshot: %+v", snap)
			}
			if tc.name == "diagonal dash" && (!snap.Dash.On || snap.DashDir != 1 || snap.DashDirY != -1) {
				t.Fatalf("mid-dash snapshot: %+v", snap)
			}

			rawYAML, err := yaml.Marshal(snap)
			if err != nil {
				t.Fatal(err)
			}
			var fromYAML platformer.ControllerSnapshot
			if err := yaml.Unmarshal(rawYAML, &fromYAML); err != nil {
				t.Fatal(err)
			}
			rawJSON, err := json.Marshal(snap)
			if err != nil {
				t.Fatal(err)
			}
			var fromJSON platformer.ControllerSnapshot
			if err := json.Unmarshal(rawJSON, &fromJSON); err != nil {
				t.Fatal(err)
			}
			if fromYAML != snap || fromJSON != snap {
				t.Fatalf("round-trip mismatch:\norig=%+v\nyaml=%+v\njson=%+v", snap, fromYAML, fromJSON)
			}

			b := newController(t, cfg, 0, 0)
			*b.Body.Body = *a.Body.Body
			b.Body.Grounded, b.Body.GroundNormal = a.Body.Grounded, a.Body.GroundNormal
			if err := b.Restore(fromYAML); err != nil {
				t.Fatalf("Restore: %v", err)
			}
			for i := range 60 {
				rA := a.Step(platformer.Input{}, grid, nil, nil, dt60)
				rB := b.Step(platformer.Input{}, grid, nil, nil, dt60)
				if !sameResult(rA, rB) || a.Body.Body.Shape != b.Body.Body.Shape || a.Body.Body.VX != b.Body.Body.VX || a.Body.Body.VY != b.Body.Body.VY ||
					a.Body.Body.OneWayDrop != b.Body.Body.OneWayDrop || a.Snapshot() != b.Snapshot() {
					t.Fatalf("step %d diverged:\nA=%+v body=%+v\nB=%+v body=%+v", i, rA, a.Body.Body, rB, b.Body.Body)
				}
			}
		})
	}
}

func TestControllerSnapshotRestoreRefusesBadDashAndDrop(t *testing.T) {
	cfg := platformer.DefaultConfig()
	cfg.DashSpeed = 300
	cfg.DashTime = 100 * time.Millisecond
	ctl, err := platformer.NewController(physics.NewCharacterBody(physics.NewBoxBody(0, 0, 12, 16)), cfg)
	if err != nil {
		t.Fatal(err)
	}
	before := ctl.Snapshot()
	for i, s := range []platformer.ControllerSnapshot{
		{Version: 1, DashDirY: 2},
		{Version: 1, DashDirY: -2},
		{Version: 1, Dash: platformer.WindowSnapshot{On: false}, DashDirY: 1},
		{Version: 1, DropUntilY: float32(math.NaN())},
		{Version: 1, Dropping: true, DropUntilY: float32(math.Inf(1))},
		{Version: 1, DropUntilY: 80},
	} {
		if err := ctl.Restore(s); err == nil {
			t.Errorf("case %d: expected error for invalid snapshot %+v", i, s)
		}
		if got := ctl.Snapshot(); got != before {
			t.Errorf("case %d: failed restore mutated state from %+v to %+v", i, before, got)
		}
	}
	for i, s := range []platformer.ControllerSnapshot{
		{Version: 1, Dash: platformer.WindowSnapshot{On: true}, DashDirY: -1},
		{Version: 1, Dash: platformer.WindowSnapshot{On: true}, DashDir: -1, DashDirY: 1},
		{Version: 1, Dropping: true, DropUntilY: 80},
		{Version: 1, Dropping: true},
	} {
		if err := ctl.Restore(s); err != nil {
			t.Errorf("case %d: Restore(%+v): %v", i, s, err)
		}
	}
}

// A drop attempt on solid ground is undone, and must not leave behind the push its trial move gave a dynamic rigid body: holding down-right into a crate under DropDown pushes it exactly as it is pushed with drops off.
func TestDropTrialDoesNotPushDynamicRigidTwice(t *testing.T) {
	run := func(drop platformer.DropInput) (*physics.RigidBody, *platformer.Controller) {
		grid := physics.NewGrid(20, 10, 16, 16)
		grid.FillRect(0, 8, 20, 2, physics.TileSolid) // floor top at Y=128
		rw := &physics.RigidWorld{}
		crate := physics.NewRigidBox(58, 117, 20, 20, 2) // left at X=48, clear of the floor
		crate.LockRotation = true
		rw.AddBody(crate)
		w := &physics.World{Tiles: grid, RigidWorld: rw}
		cfg := platformer.DefaultConfig()
		cfg.DropThrough = drop
		c := newController(t, cfg, 30, 112)
		c.Body.MoveOptions = physics.MoveOptions{PushDynamicRigid: true, MaxPushImpulse: 300, PushMassRatio: 1}
		w.Add(c.Body.Body)
		for range 40 {
			c.StepWorld(platformer.Input{Move: 1, MoveY: 1}, w, nil, nil, dt60)
			rw.Step(dt60)
		}
		return crate, c
	}
	crateDrop, cDrop := run(platformer.DropDown)
	crateNone, cNone := run(platformer.DropNone)
	if !(crateNone.X > 58) {
		t.Fatalf("the crate was never pushed: X=%v", crateNone.X)
	}
	if crateDrop.X != crateNone.X || crateDrop.VX != crateNone.VX || cDrop.Body.Body.Bounds() != cNone.Body.Body.Bounds() {
		t.Fatalf("drop trials changed the push: crate X=%v VX=%v body=%v, want X=%v VX=%v body=%v", crateDrop.X, crateDrop.VX, cDrop.Body.Body.Bounds(), crateNone.X, crateNone.VX, cNone.Body.Body.Bounds())
	}
	if cDrop.Body.Body.OneWayDrop || !cDrop.Body.Grounded {
		t.Fatalf("drop on solid ground left oneWayDrop=%v grounded=%v", cDrop.Body.Body.OneWayDrop, cDrop.Body.Grounded)
	}
}
