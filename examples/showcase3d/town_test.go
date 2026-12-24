package main

import (
	"bytes"
	"io/fs"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const step = time.Second / stepRate

// TestSceneIsCanonical checks that the square's scene file is in the form sceneformat.Encode writes, so saving it from the editor changes nothing.
func TestSceneIsCanonical(t *testing.T) {
	data, err := fs.ReadFile(projectFiles, levelScenePath)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{File: levelScenePath})
	if err != nil {
		t.Fatal(err)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil || !bytes.Equal(out, data) {
		t.Fatalf("%s is not canonical (%v)", levelScenePath, err)
	}
}

// TestEffectsAreCanonicalAndOnTheGPU checks the particle files round-trip and ask for the GPU simulator.
func TestEffectsAreCanonicalAndOnTheGPU(t *testing.T) {
	for _, name := range []string{firefliesPath, embersPath} {
		data, err := fs.ReadFile(projectFiles, name)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := particles.UnmarshalConfig3DYAML(data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if cfg.Simulation != particles.SimulationGPU {
			t.Errorf("%s: simulation = %q, want gpu", name, cfg.Simulation)
		}
		out, err := particles.MarshalConfig3DYAML(cfg)
		if err != nil || !bytes.Equal(out, data) {
			t.Errorf("%s is not canonical (%v):\n%s", name, err, out)
		}
	}
}

func loadTestTown(t *testing.T) *town {
	t.Helper()
	tw, err := loadTown(projectFiles)
	if err != nil {
		t.Fatal(err)
	}
	return tw
}

func TestTownLoadsTheSquare(t *testing.T) {
	tw := loadTestTown(t)
	if len(tw.lamps) != 10 || tw.fire == nil {
		t.Errorf("lamps = %d, fire light = %v; want 10 lanterns and the fire basket", len(tw.lamps), tw.fire != nil)
	}
	if len(tw.solids) < 50 {
		t.Errorf("solid footprints = %d, want the houses, stalls, trees and lanterns", len(tw.solids))
	}
	for _, f := range tw.solids {
		if !(f.minX >= 1.5) && !(f.maxX <= -1.5) && !(f.minZ >= 4.5) && !(f.maxZ <= 2.5) {
			t.Errorf("a footprint %+v covers the hero's start", f)
		}
	}
}

// TestHeroWalksAwayFromTheCameraAndStopsAtTheFountain pushes the stick forward from the start: the hero walks north, toward the fountain, and the fountain stops them.
func TestHeroWalksAwayFromTheCameraAndStopsAtTheFountain(t *testing.T) {
	tw := loadTestTown(t)
	tw.camYaw, tw.prevCamYaw = 0, 0
	start := tw.heroPos
	for range stepRate * 4 {
		tw.step(controls{moveY: 1}, step)
	}
	if !(tw.heroPos.Z < start.Z-0.5) {
		t.Fatalf("hero at %v after walking forward from %v, want them north of the start", tw.heroPos, start)
	}
	if r := math.Hypot(float64(tw.heroPos.X), float64(tw.heroPos.Z)); !(r >= 1.6) {
		t.Fatalf("hero at %v is inside the fountain", tw.heroPos)
	}
	if tw.hero.clip != "walk" {
		t.Errorf("clip = %q while walking, want walk", tw.hero.clip)
	}
	tw.step(controls{}, step)
	if tw.hero.clip != "idle" {
		t.Errorf("clip = %q after letting go, want idle", tw.hero.clip)
	}
}

func TestSprintIsFasterThanWalking(t *testing.T) {
	walk, run := loadTestTown(t), loadTestTown(t)
	for range stepRate {
		walk.step(controls{moveY: -1}, step)
		run.step(controls{moveY: -1, sprint: true}, step)
	}
	if dw, dr := walk.heroPos.Sub(walk.prevHeroPos).Len(), run.heroPos.Sub(run.prevHeroPos).Len(); !(dr > dw*1.5) {
		t.Fatalf("sprint step %v, walk step %v; want sprinting much faster", dr, dw)
	}
	if run.hero.clip != "sprint" {
		t.Errorf("clip = %q, want sprint", run.hero.clip)
	}
}

// TestNightLightsTheLanterns checks the time of day: the sun is up in the afternoon with the lanterns dark, and at night the moon lights the square and the lanterns are on.
func TestNightLightsTheLanterns(t *testing.T) {
	tw := loadTestTown(t)
	tw.setHour(15)
	if !(tw.Light.ToSun.Y > 0.3) || tw.Light.Night != 0 || *tw.lamps[0].Doc.Intensity != 0 {
		t.Fatalf("15:00: sun %v, night %v, lantern %v; want the sun up and the lanterns off", tw.Light.ToSun, tw.Light.Night, *tw.lamps[0].Doc.Intensity)
	}
	tw.setHour(22)
	if !(tw.Light.ToSun.Y < 0) || tw.Light.Night != 1 || !(*tw.lamps[0].Doc.Intensity >= tw.lampIntensity*0.9) {
		t.Fatalf("22:00: sun %v, night %v, lantern %v; want night and the lanterns on", tw.Light.ToSun, tw.Light.Night, *tw.lamps[0].Doc.Intensity)
	}
	if fwd := tw.sun.Node.WorldTransform().Rot.RotateVec3(math3d.Vec3Forward()); !(fwd.Sub(moonDirection.Scale(-1)).Len() <= 1e-3) {
		t.Errorf("key light shines along %v at night, want away from the moon %v", fwd, moonDirection.Scale(-1))
	}
	tw.step(controls{timeScale: 1}, time.Hour/3600)
	if !(tw.Hour > 22) {
		t.Errorf("hour = %v after a step forward in time, want after 22", tw.Hour)
	}
}

func TestSunPath(t *testing.T) {
	if d := sunDirection(12); !(d.Y >= 0.8) || !(d.Z > 0) {
		t.Errorf("noon sun %v, want high in the south", d)
	}
	if d := sunDirection(sunsetHour); !(math.Abs(float64(d.Y)) <= 1e-5) || !(d.X < 0) {
		t.Errorf("sunset sun %v, want on the western horizon", d)
	}
	if got := formatClock(19.75); got != "19:45" {
		t.Errorf("formatClock(19.75) = %q", got)
	}
}

// TestAttractIsDeterministic plays the same stretch of the take twice and checks every step matches: a recording made from it is the same every time.
func TestAttractIsDeterministic(t *testing.T) {
	record := func() []math3d.Vec3 {
		tw := loadTestTown(t)
		var a attract
		tw.startAttract(&a)
		var out []math3d.Vec3
		for i := range stepRate * 8 {
			tw.stepAttract(&a, step)
			if i%15 == 0 {
				cam := attractCamera(a.progress(), 16.0/9)
				out = append(out, tw.heroPos, tw.walkerNode.Local.Pos, cam.Pos, math3d.Vec3{X: float32(tw.Hour)})
			}
		}
		return out
	}
	a, b := record(), record()
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("take differs at sample %d: %v vs %v", i, a[i], b[i])
		}
	}
}

func TestAttractTake(t *testing.T) {
	tw := loadTestTown(t)
	var a attract
	tw.startAttract(&a)
	if !(math.Abs(tw.Hour-attractStartHour) <= 1e-9) {
		t.Fatalf("take starts at %v, want %v", tw.Hour, attractStartHour)
	}
	for range attractSteps - 1 {
		tw.stepAttract(&a, step)
		if cam := attractCamera(a.progress(), 16.0/9); !(cam.Pos.Y >= 1) || !(math.Hypot(float64(cam.Pos.X), float64(cam.Pos.Z)) >= 6) {
			t.Fatalf("camera at %v at step %d, want it above the ground and outside the square's middle", cam.Pos, a.steps)
		}
	}
	if !(math.Abs(tw.Hour-attractEndHour) <= 0.05) {
		t.Fatalf("take ends at %v, want about %v", tw.Hour, attractEndHour)
	}
	tw.stepAttract(&a, step)
	if a.steps != 0 || !(math.Abs(tw.Hour-attractStartHour) <= 1e-9) {
		t.Fatalf("after the last step the take is at step %d, %v; want it to start over", a.steps, tw.Hour)
	}
}
