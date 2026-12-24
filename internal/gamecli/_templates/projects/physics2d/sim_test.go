package main

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// levelIndex returns the index of the level with id.
func levelIndex(t testing.TB, id string) int {
	t.Helper()
	for i, l := range Levels.Levels {
		if l.ID == id {
			return i
		}
	}
	t.Fatalf("no level %q", id)
	return -1
}

// TestLevelsSettleUntouched checks that every level's stage comes to rest on its own within the settle steps, with nothing broken, no joint snapped and every target standing.
func TestLevelsSettleUntouched(t *testing.T) {
	for i := range Levels.Levels {
		l := &Levels.Levels[i]
		s := NewSim(l, Physics)
		switch {
		case !s.Resting():
			t.Errorf("%s does not rest within %d steps", l.ID, Physics.World.SettleSteps)
		case s.TargetsLeft != l.Targets() || s.Score != 0 || s.JointsBroken != 0:
			t.Errorf("%s broke as it settled: %d of %d targets standing, score %d, %d joints broken", l.ID, s.TargetsLeft, l.Targets(), s.Score, s.JointsBroken)
		case !s.CanLaunch():
			t.Errorf("%s is not ready for the first launch", l.ID)
		}
	}
}

// TestEveryShotOfTheBotsWinsSettles checks that the stage rests within the settle steps after every launch of the shortest win of each level, rather than only running out of time.
func TestEveryShotOfTheBotsWinsSettles(t *testing.T) {
	for i := range Levels.Levels {
		l := &Levels.Levels[i]
		aims := solveLevel(t, i)
		if n := settleAfterLaunches(i, aims); n > Physics.World.SettleSteps {
			t.Errorf("%s: a launch of %v took %d steps to rest, the most allowed being %d", l.ID, aims, n, Physics.World.SettleSteps)
		}
	}
}

// TestLaunchDirsMatchTheAngles checks the table of launch directions against math.Sincos, to the last bits it may round differently.
func TestLaunchDirsMatchTheAngles(t *testing.T) {
	for i, d := range launchDirs {
		angle := minAngle + i
		sin, cos := math.Sincos(float64(angle) * math.Pi / 180)
		if !(math.Abs(d[0]-cos) <= 1e-15) || !(math.Abs(d[1]-sin) <= 1e-15) {
			t.Errorf("%d degrees: the table holds cos %v and sin %v, want %v and %v", angle, d[0], d[1], cos, sin)
		}
	}
}

// TestALaunchReplaysToTheSameWorld steps two independent plays of the same launches on the joint level, a pair of shots that snap a rope, and checks that their worlds share a checksum on every step.
func TestALaunchReplaysToTheSameWorld(t *testing.T) {
	i := levelIndex(t, "hanging-gardens")
	aims := solveLevel(t, i)
	if at, runA, runB, ok := random.CheckSteps(2*Physics.World.SettleSteps, func() func(int) uint64 {
		s := NewSim(&Levels.Levels[i], Physics)
		next := 0
		return func(int) uint64 {
			if next < len(aims) && s.CanLaunch() {
				s.Launch(aims[next])
				next++
			}
			s.Step()
			return s.Checksum()
		}
	}, func(a, b uint64) bool { return a == b }); !ok {
		t.Fatalf("simulation diverged at step %d:\nrun A: %#v\nrun B: %#v", at, runA, runB)
	}
}

// TestAShotSnapsAJoint plays the joint level's shortest win and checks that a rope snaps on the way, with a burst for it.
func TestAShotSnapsAJoint(t *testing.T) {
	i := levelIndex(t, "hanging-gardens")
	s := NewSim(&Levels.Levels[i], Physics)
	burst := false
	for _, a := range solveLevel(t, i) {
		if !s.Launch(a) {
			t.Fatalf("the launch at %v did not go", a)
		}
		for s.Status() != Won && !s.Ready() {
			s.Step()
			for _, b := range s.Bursts {
				burst = burst || b.Joint
			}
		}
	}
	if s.Status() != Won || s.JointsBroken == 0 || !burst {
		t.Fatalf("status %v with %d joints broken, a joint burst %v; want a win that snaps a joint", s.Status(), s.JointsBroken, burst)
	}
}

// TestRunningOutOfLaunchesLoses spends the first level's launches on a shot that falls short and checks that the level is lost once the last one rests, and takes no more.
func TestRunningOutOfLaunchesLoses(t *testing.T) {
	l := &Levels.Levels[0]
	s := NewSim(l, Physics)
	short := Aim{Angle: 60, Power: 60}
	for k := range l.Launches {
		if s.Status() != Playing {
			t.Fatalf("status %v before launch %d", s.Status(), k+1)
		}
		s.Play(short)
	}
	if s.Status() != Lost || s.TargetsLeft != l.Targets() || s.LaunchesLeft() != 0 {
		t.Fatalf("status %v with %d targets and %d launches left, want Lost with every target standing", s.Status(), s.TargetsLeft, s.LaunchesLeft())
	}
	if s.Launch(short) {
		t.Fatal("a lost level took another launch")
	}
	if s.FinalScore() != s.Score {
		t.Fatalf("a loss scored %d, want %d with no bonus", s.FinalScore(), s.Score)
	}
}

// TestFullPowerShotDoesNotTunnel launches at full power, with the launch speed raised eightfold, at a wall thinner than the projectile travels in a substep, and checks that it never passes it.
func TestFullPowerShotDoesNotTunnel(t *testing.T) {
	const wallX = 600
	l := &Level{
		ID: "wall", Name: "Wall", Pack: "test", Launches: 1, Stars: Stars{Three: 1, Two: 1},
		Bodies: []Body{
			{Shape: shapeBox, At: []int{wallX, 420}, Size: []int{4, 800}, Material: "stone", Fixed: true},
			{Shape: shapeBall, At: []int{900, 798}, Size: []int{44, 44}, Material: "target", Target: true},
		},
	}
	for _, speedUp := range []float64{1, 8} {
		tt := *Physics
		tt.Slingshot.LaunchSpeed *= speedUp
		perSubstep := tt.Slingshot.LaunchSpeed / float64(tt.World.StepRate*tt.World.Substeps)
		s := NewSim(l, &tt)
		if !s.Launch(Aim{Angle: 0, Power: maxPower}) {
			t.Fatal("the launch did not go")
		}
		for range Physics.World.SettleSteps {
			s.Step()
			if b := s.Projectile(); b != nil && !(b.X <= wallX) {
				t.Fatalf("at %v px a substep, the projectile passed the wall to x %.1f", math.Round(perSubstep), b.X)
			}
			if s.Ready() {
				break
			}
		}
		if s.TargetsLeft != 1 {
			t.Fatalf("at %v px a substep, the target behind the wall was cleared", math.Round(perSubstep))
		}
	}
}

// TestFullPowerShotDoesNotTunnelAPlank launches at full power, with the launch speed raised eightfold, at a thin stone plank standing free on the ground, which a bullet is swept against apart from static bodies, and checks that the projectile first strikes it before passing its far edge.
func TestFullPowerShotDoesNotTunnelAPlank(t *testing.T) {
	const plankX, halfWidth = 600, 2
	l := &Level{
		ID: "plank", Name: "Plank", Pack: "test", Launches: 1, Stars: Stars{Three: 1, Two: 1},
		Bodies: []Body{
			{Shape: shapeBox, At: []int{plankX, 720}, Size: []int{2 * halfWidth, 200}, Material: "stone"},
			{Shape: shapeBall, At: []int{900, 798}, Size: []int{44, 44}, Material: "target", Target: true},
		},
	}
	for _, speedUp := range []float64{1, 8} {
		tt := *Physics
		tt.Slingshot.LaunchSpeed *= speedUp
		perSubstep := tt.Slingshot.LaunchSpeed / float64(tt.World.StepRate*tt.World.Substeps)
		s := NewSim(l, &tt)
		if !s.Resting() {
			t.Fatal("the plank does not stand at rest")
		}
		if !s.Launch(Aim{Angle: 0, Power: maxPower}) {
			t.Fatal("the launch did not go")
		}
		for range Physics.World.SettleSteps {
			s.Step()
			if s.struck {
				break
			}
			b := s.Projectile()
			if b == nil {
				t.Fatalf("at %v px a substep, the projectile left the stage before striking anything", math.Round(perSubstep))
			}
			if !(b.X <= plankX+halfWidth) {
				t.Fatalf("at %v px a substep, the projectile passed the plank to x %.1f before striking anything", math.Round(perSubstep), b.X)
			}
		}
		if !s.struck {
			t.Fatalf("at %v px a substep, the projectile never struck the plank", math.Round(perSubstep))
		}
	}
}

// TestPreviewFollowsTheFlight checks that the trajectory preview lies on the path the projectile takes, as both use the world's gravity and substeps.
func TestPreviewFollowsTheFlight(t *testing.T) {
	l := &Level{
		ID: "open", Name: "Open", Pack: "test", Launches: 1, Stars: Stars{Three: 1, Two: 1},
		Bodies: []Body{{Shape: shapeBall, At: []int{1580, 798}, Size: []int{44, 44}, Material: "target", Target: true}},
	}
	for _, aim := range []Aim{{Angle: 20, Power: 60}, {Angle: 45, Power: 100}, {Angle: 70, Power: 80}} {
		s := NewSim(l, Physics)
		dots := s.Preview(aim, previewDots)
		if len(dots) < 3 {
			t.Fatalf("%v: %d preview dots", aim, len(dots))
		}
		s.Launch(aim)
		for k, d := range dots[:3] {
			for range 3 {
				s.Step()
			}
			b := s.Projectile()
			if dx, dy := float64(b.X)-float64(d.X), float64(b.Y)-float64(d.Y); !(math.Hypot(dx, dy) <= 2) {
				t.Fatalf("%v: dot %d at (%.1f, %.1f), the projectile at (%.1f, %.1f)", aim, k+1, d.X, d.Y, b.X, b.Y)
			}
		}
	}
}
