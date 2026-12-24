package perception3d_test

import (
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/ai/perception3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const (
	teamGuards  ai.Team = 1
	teamIntrude ai.Team = 2
	step                = time.Second / 60
)

func wallWorld() *physics3d.World {
	w := physics3d.NewWorld()
	wall := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 2, Y: 2, Z: 0.5}}), physics3d.Vec3{Z: -10})
	wall.Layer = layerWalls
	w.AddBody(wall)
	return w
}

const layerWalls physics3d.LayerMask = 1 << 1

func guard() *perception3d.Perception {
	return &perception3d.Perception{
		Self:        1,
		Team:        teamGuards,
		Forward:     math3d.Vec3{}, // -Z
		EyeOffset:   math3d.Vec3{Y: 1.5},
		Sight:       ai.SightConfig{Range: 30, HalfAngle: float32(math.Pi / 6), PeripheralRange: 2},
		Hearing:     ai.HearingConfig{Range: 10},
		ForgetAfter: time.Second,
	}
}

func TestSightConeOccluderAndHearing(t *testing.T) {
	g := guard()
	sys := perception3d.System{LineOfSight: perception3d.PhysicsLineOfSight(wallWorld(), layerWalls), Budget: 8}
	sys.Add(g)
	targets := []perception3d.Target{
		{ID: 10, Team: teamIntrude, Pos: math3d.Vec3{Y: 1.5, Z: -20}},          // behind the wall
		{ID: 11, Team: teamIntrude, Pos: math3d.Vec3{X: 5, Y: 1.5, Z: -20}},    // in the cone, clear of the wall
		{ID: 12, Team: teamIntrude, Pos: math3d.Vec3{Y: 1.5, Z: 10}},           // behind the agent
		{ID: 13, Team: teamIntrude, Pos: math3d.Vec3{X: 1, Y: 1.5, Z: 1}},      // peripheral
		{ID: 14, Team: teamIntrude, Pos: math3d.Vec3{Y: 25, Z: -5}},            // high above, outside the cone
		{ID: 15, Team: teamIntrude, Pos: math3d.Vec3{X: 20, Y: 1.5, Z: -0.01}}, // to the side
		{ID: 16, Team: teamGuards, Pos: math3d.Vec3{Y: 1.5, Z: -5}},            // a friend
		{ID: 1, Team: teamIntrude, Pos: math3d.Vec3{Y: 1.5, Z: -5}},            // itself
	}
	sys.Step(step, targets)
	var got []ai.StimulusID
	for _, tg := range targets {
		if g.Sees(tg.ID) {
			got = append(got, tg.ID)
		}
	}
	if !reflect.DeepEqual(got, []ai.StimulusID{11, 13}) {
		t.Fatalf("seen %v", got)
	}
	if ev := g.Events(); len(ev) != 2 || ev[0].Kind != ai.EventGained || ev[0].Memory.Pos != targets[1].Pos || ev[0].Memory.Sense != ai.SenseSight {
		t.Fatalf("events %+v", ev)
	}
	if st := sys.Stats(); st.Candidates != 3 || st.Checks != 3 || st.Deferred != 0 {
		t.Fatalf("stats %+v", st)
	}

	sys.PostNoise(perception3d.Noise{Source: 30, Team: teamIntrude, Pos: math3d.Vec3{X: 3, Y: 1.5}, Loudness: 1})
	sys.PostNoise(perception3d.Noise{Source: 31, Team: teamIntrude, Pos: math3d.Vec3{X: 30, Y: 1.5}, Loudness: 2})
	sys.Step(step, nil)
	m, ok := g.Memory(30)
	if !ok || m.Pos != (math3d.Vec3{X: 3, Y: 1.5}) || m.Sense != ai.SenseHearing || m.Vel != (math3d.Vec3{}) || !(math.Abs(float64(m.Strength)-0.7) <= 1e-6) {
		t.Fatalf("heard memory %+v %v", m, ok)
	}
	if _, ok := g.Memory(31); ok {
		t.Fatal("heard a noise beyond range × loudness")
	}
	mems := g.Memories()
	if len(mems) != 3 || mems[0].ID != 11 || mems[0].Visible || mems[0].Age != step {
		t.Fatalf("memories %+v", mems)
	}

	// Every memory is forgotten a second after it was last sensed.
	forgotten := 0
	for range 61 {
		sys.Step(step, nil)
		for _, ev := range g.Events() {
			if ev.Kind == ai.EventForgotten {
				forgotten++
			}
		}
	}
	if forgotten != 3 || len(g.Memories()) != 0 {
		t.Fatalf("forgotten %d, memories %+v", forgotten, g.Memories())
	}
}

func TestBudgetAndMembership(t *testing.T) {
	var calls int
	sys := perception3d.System{Budget: 2, LineOfSight: func(from, to math3d.Vec3) bool { calls++; return true }}
	var ps []*perception3d.Perception
	for i := range 3 {
		p := &perception3d.Perception{Pos: math3d.Vec3{X: float32(i)}, Sight: ai.SightConfig{Range: 100, HalfAngle: math.Pi}}
		sys.Add(p)
		sys.Add(p)
		ps = append(ps, p)
	}
	targets := []perception3d.Target{{ID: 5, Team: 2, Pos: math3d.Vec3{Z: -5}}, {ID: 6, Team: 2, Pos: math3d.Vec3{Z: 5}}}
	for s := range 3 {
		calls = 0
		sys.Step(step, targets)
		if calls != 2 || sys.Stats().Deferred != 4 {
			t.Fatalf("step %d: %d calls, stats %+v", s, calls, sys.Stats())
		}
	}
	for i, p := range ps {
		if len(p.Memories()) != 2 || len(p.AppendMemories(nil)) != 2 {
			t.Fatalf("agent %d after a full round: %+v", i, p.Memories())
		}
	}
	if sys.Len() != 3 || !sys.Remove(ps[0]) || sys.Remove(ps[0]) || sys.Len() != 2 {
		t.Fatal("Remove")
	}
	var other perception3d.System
	other.Add(ps[0])
	if other.Len() != 1 {
		t.Fatal("a removed perception did not join another system")
	}
	ps[0].Clear()
	if len(ps[0].Memories()) != 0 || len(ps[0].Events()) != 0 {
		t.Fatal("Clear")
	}
	if !ps[1].Forget(5) || ps[1].Forget(5) {
		t.Fatal("Forget")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("adding to a second system did not panic")
		}
	}()
	other.Add(ps[1])
}

func TestLoopDeterminism(t *testing.T) {
	w := wallWorld()
	run := func() []string {
		var log []string
		g := guard()
		g.Sight.Detect = ai.DetectAll
		sys := perception3d.System{LineOfSight: perception3d.PhysicsLineOfSight(w, 0), Budget: 1, Attitude: func(observer, other ai.Team) ai.Attitude { return ai.Hostile }}
		sys.Add(g)
		target := perception3d.Target{ID: 9, Team: teamGuards, Pos: math3d.Vec3{X: -15, Y: 1.5, Z: -20}, Vel: math3d.Vec3{X: 6}}
		frame := 0
		loop := &gameloop.Loop{
			Rate: 60,
			Update: func(dt time.Duration) {
				frame++
				target.Pos = target.Pos.Add(target.Vel.Scale(float32(dt.Seconds())))
				sys.Step(dt, []perception3d.Target{target, {ID: 8, Pos: math3d.Vec3{X: 1, Y: 1.5, Z: -25}}})
				for _, ev := range g.Events() {
					log = append(log, fmt.Sprintf("%d %v %d %v", frame, ev.Kind, ev.Memory.ID, ev.Memory.Pos))
				}
			},
		}
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			loop.Run(cx)
			return core.View{}
		})
		app.Advance(6 * time.Second)
		return log
	}
	a, b := run(), run()
	if len(a) < 3 || !reflect.DeepEqual(a, b) {
		t.Fatalf("not deterministic or no events:\n%v\n%v", a, b)
	}
}

func TestNonFiniteInputsAndNilLineOfSight(t *testing.T) {
	nan := float32(math.NaN())
	g := guard()
	g.Forward = math3d.Vec3{X: nan, Y: nan, Z: nan} // falls back to -Z
	sys := perception3d.System{Budget: 1}
	sys.Add(g)
	targets := []perception3d.Target{
		{ID: 10, Team: teamIntrude, Pos: math3d.Vec3{Y: 1.5, Z: -20}, Vel: math3d.Vec3{X: nan}},
		{ID: 11, Team: teamIntrude, Pos: math3d.Vec3{X: 2, Y: 1.5, Z: -20}},
		{ID: 12, Team: teamIntrude, Pos: math3d.Vec3{X: nan, Y: 1.5, Z: -20}},
	}
	sys.PostNoise(perception3d.Noise{Source: 20, Team: teamIntrude, Pos: math3d.Vec3{Z: float32(math.Inf(-1))}, Loudness: 1})
	sys.Step(step, targets)
	if !g.Sees(10) || !g.Sees(11) || g.Sees(12) {
		t.Fatalf("seen 10 %v 11 %v 12 %v", g.Sees(10), g.Sees(11), g.Sees(12))
	}
	if _, heard := g.Memory(20); heard {
		t.Fatal("a noise at an infinite distance was heard")
	}
	if got, want := sys.Stats(), (ai.PerceptionStats{Candidates: 2}); got != want {
		t.Fatalf("stats = %+v, want %+v", got, want)
	}
	for s := range 3 {
		sys.Step(step, targets)
		if len(g.Events()) != 0 {
			t.Fatalf("step %d: events %+v", s, g.Events())
		}
	}
	if m, _ := g.Memory(10); m.Vel != (math3d.Vec3{}) {
		t.Fatalf("remembered velocity = %v, want zero", m.Vel)
	}
}

func TestCopyAndRemove(t *testing.T) {
	var sys perception3d.System
	g1 := guard()
	sys.Add(g1)
	target := []perception3d.Target{{ID: 10, Team: teamIntrude, Pos: math3d.Vec3{Y: 1.5, Z: -5}}}
	sys.Step(step, target)

	// A copy of an added Perception is a separate agent with its own memories.
	g2 := *g1
	sys.Add(&g2)
	if sys.Len() != 2 || !g2.Forget(10) || !g1.Sees(10) || len(g2.Events()) != 0 {
		t.Fatalf("copy: Len %d, original sees %v, copy events %+v", sys.Len(), g1.Sees(10), g2.Events())
	}

	// A removed agent keeps its memories but sees nothing and reports no events.
	sys.Remove(g1)
	if m, ok := g1.Memory(10); !ok || m.Visible || g1.Sees(10) || len(g1.Events()) != 0 {
		t.Fatalf("after Remove: memory %+v %v, events %+v", m, ok, g1.Events())
	}
	sys.Step(step, target)
	if !g2.Sees(10) || g1.Sees(10) {
		t.Fatalf("after a step: copy sees %v, removed original sees %v", g2.Sees(10), g1.Sees(10))
	}
}

func TestSeparateVerticalFOV(t *testing.T) {
	// 120° horizontal (HalfAngle=60°) × 60° vertical (VerticalHalfAngle=30°), facing -Z, Up +Y.
	g := &perception3d.Perception{
		Self:    1,
		Team:    teamGuards,
		Forward: math3d.Vec3{Z: -1},
		Sight: ai.SightConfig{
			Range:             30,
			HalfAngle:         float32(math.Pi / 3),
			VerticalHalfAngle: float32(math.Pi / 6),
		},
		ForgetAfter: time.Second,
	}
	var sys perception3d.System
	sys.Add(g)

	deg := func(d float64) float64 { return d * math.Pi / 180 }
	targets := []perception3d.Target{
		{ID: 10, Team: teamIntrude, Pos: math3d.Vec3{Z: -10}},                                                                   // straight ahead
		{ID: 11, Team: teamIntrude, Pos: math3d.Vec3{X: float32(10 * math.Sin(deg(50))), Z: float32(-10 * math.Cos(deg(50)))}},  // 50° yaw, 0° pitch -> in
		{ID: 12, Team: teamIntrude, Pos: math3d.Vec3{X: float32(10 * math.Sin(deg(70))), Z: float32(-10 * math.Cos(deg(70)))}},  // 70° yaw, 0° pitch -> out
		{ID: 13, Team: teamIntrude, Pos: math3d.Vec3{Y: float32(10 * math.Sin(deg(25))), Z: float32(-10 * math.Cos(deg(25)))}},  // 0° yaw, +25° pitch -> in
		{ID: 14, Team: teamIntrude, Pos: math3d.Vec3{Y: float32(-10 * math.Sin(deg(25))), Z: float32(-10 * math.Cos(deg(25)))}}, // 0° yaw, -25° pitch -> in
		{ID: 15, Team: teamIntrude, Pos: math3d.Vec3{Y: 10, Z: -10}},                                                            // 0° yaw, +45° pitch -> out (would be in symmetric 60° cone!)
		{ID: 16, Team: teamIntrude, Pos: math3d.Vec3{Y: -10, Z: -10}},                                                           // 0° yaw, -45° pitch -> out
		{ID: 17, Team: teamIntrude, Pos: math3d.Vec3{Y: 10}},                                                                    // directly overhead -> out
		{ID: 18, Team: teamIntrude, Pos: math3d.Vec3{Y: -10}},                                                                   // directly below -> out
		{ID: 19, Team: teamIntrude, Pos: math3d.Vec3{Z: 10}},                                                                    // directly behind -> out
	}
	sys.Step(step, targets)
	var seen []ai.StimulusID
	for _, tg := range targets {
		if g.Sees(tg.ID) {
			seen = append(seen, tg.ID)
		}
	}
	if want := []ai.StimulusID{10, 11, 13, 14}; !reflect.DeepEqual(seen, want) {
		t.Fatalf("separate vertical FOV seen = %v, want %v", seen, want)
	}

	// VerticalHalfAngle == 0 falls back to a symmetric 60° cone, so +45° and -45° pitch are now seen.
	g.Sight.VerticalHalfAngle = 0
	sys.Step(step, targets)
	if !g.Sees(15) || !g.Sees(16) || g.Sees(17) || g.Sees(18) {
		t.Fatalf("symmetric fallback: 15=%v 16=%v 17=%v 18=%v", g.Sees(15), g.Sees(16), g.Sees(17), g.Sees(18))
	}

	// VerticalHalfAngle >= π/2 lifts the vertical bound (overhead/below in view, behind still rejected).
	g.Sight.VerticalHalfAngle = float32(math.Pi / 2)
	sys.Step(step, targets)
	if !g.Sees(15) || !g.Sees(17) || !g.Sees(18) || g.Sees(19) {
		t.Fatalf("full vertical: 15=%v 17=%v 18=%v 19=%v", g.Sees(15), g.Sees(17), g.Sees(18), g.Sees(19))
	}

	// Wide horizontal FOV (240° total => HalfAngle=120°) combined with narrow 30° vertical half-angle.
	g.Sight.HalfAngle = float32(2 * math.Pi / 3)
	g.Sight.VerticalHalfAngle = float32(math.Pi / 6)
	wideTargets := []perception3d.Target{
		{ID: 20, Team: teamIntrude, Pos: math3d.Vec3{X: float32(10 * math.Sin(deg(105))), Z: float32(-10 * math.Cos(deg(105)))}},        // 105° yaw, 0° pitch -> in
		{ID: 21, Team: teamIntrude, Pos: math3d.Vec3{X: float32(10 * math.Sin(deg(150))), Z: float32(-10 * math.Cos(deg(150)))}},        // 150° yaw -> out
		{ID: 22, Team: teamIntrude, Pos: math3d.Vec3{X: float32(10 * math.Sin(deg(105))), Y: 10, Z: float32(-10 * math.Cos(deg(105)))}}, // 105° yaw, 45° pitch -> out
	}
	sys.Step(step, wideTargets)
	if !g.Sees(20) || g.Sees(21) || g.Sees(22) {
		t.Fatalf("wide horizontal FOV: 20=%v 21=%v 22=%v", g.Sees(20), g.Sees(21), g.Sees(22))
	}

	// Custom rolled Up axis (+X): horizontal is now along world Y, vertical along world X.
	g.Forward = math3d.Vec3{Z: -1}
	g.Up = math3d.Vec3{X: 1}
	g.Sight.HalfAngle = float32(math.Pi / 3)
	g.Sight.VerticalHalfAngle = float32(math.Pi / 6)
	rolledTargets := []perception3d.Target{
		{ID: 30, Team: teamIntrude, Pos: math3d.Vec3{X: 10, Z: -10}}, // 45° along Up (+X) -> rejected by 30° vertical
		{ID: 31, Team: teamIntrude, Pos: math3d.Vec3{Y: 10, Z: -10}}, // 45° along Right (-Y) -> accepted by 60° horizontal
	}
	sys.Step(step, rolledTargets)
	if g.Sees(30) || !g.Sees(31) {
		t.Fatalf("rolled Up: 30=%v 31=%v", g.Sees(30), g.Sees(31))
	}

	// Gimbal-lock edge case: Forward parallel to Up (looking straight up +Y).
	g.Forward = math3d.Vec3{Y: 1}
	g.Up = math3d.Vec3{Y: 1}
	sys.Step(step, []perception3d.Target{
		{ID: 40, Team: teamIntrude, Pos: math3d.Vec3{Y: 10}},  // directly along Forward
		{ID: 41, Team: teamIntrude, Pos: math3d.Vec3{Y: -10}}, // behind Forward
	})
	if !g.Sees(40) || g.Sees(41) {
		t.Fatalf("gimbal lock: 40=%v 41=%v", g.Sees(40), g.Sees(41))
	}

	// Negative or NaN VerticalHalfAngle disables primary cone while peripheral still works.
	g.Forward = math3d.Vec3{Z: -1}
	g.Up = math3d.Vec3{Y: 1}
	g.Sight.PeripheralRange = 3
	for _, bad := range []float32{-0.2, float32(math.NaN())} {
		g.Sight.VerticalHalfAngle = bad
		sys.Step(step, []perception3d.Target{
			{ID: 50, Team: teamIntrude, Pos: math3d.Vec3{Z: -10}}, // primary cone only
			{ID: 51, Team: teamIntrude, Pos: math3d.Vec3{Z: -2}},  // within peripheral
		})
		if g.Sees(50) || !g.Sees(51) {
			t.Fatalf("VerticalHalfAngle=%v: 50=%v 51=%v", bad, g.Sees(50), g.Sees(51))
		}
	}
}

func TestAcousticOcclusionAndAttenuation(t *testing.T) {
	// Two walls along -Z at z=-5 (wall1) and z=-9 (wall2), plus a trigger at z=-2.
	w := physics3d.NewWorld()
	wall1Def := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 5, Y: 5, Z: 0.25}}), physics3d.Vec3{Z: -5})
	wall1Def.Layer = layerWalls
	wall1 := w.AddBody(wall1Def)
	wall2Def := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 5, Y: 5, Z: 0.25}}), physics3d.Vec3{Z: -9})
	wall2Def.Layer = layerWalls
	wall2 := w.AddBody(wall2Def)
	trig := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 5, Y: 5, Z: 0.25}}), physics3d.Vec3{Z: -2})
	trig.Layer = layerWalls
	trig.IsTrigger = true
	w.AddBody(trig)

	g := &perception3d.Perception{
		Self:        1,
		Team:        teamGuards,
		EyeOffset:   math3d.Vec3{Y: 1.5},
		Hearing:     ai.HearingConfig{Range: 20},
		ForgetAfter: time.Second,
	}
	sys := perception3d.System{
		SoundOcclusion: perception3d.PhysicsSoundOcclusion(w, layerWalls, 0.5),
	}
	sys.Add(g)

	// 1. Open footstep (only crosses trigger, which is ignored): dist=4, reach=20 -> strength = 1 - 4/20 = 0.8.
	sys.PostNoise(perception3d.Noise{Source: 10, Team: teamIntrude, Pos: math3d.Vec3{Y: 1.5, Z: -4}, Loudness: 1})
	// 2. Behind 1 wall: dist=8, effective reach=20*0.5=10 -> heard with strength = 1 - 8/10 = 0.2.
	sys.PostNoise(perception3d.Noise{Source: 11, Team: teamIntrude, Pos: math3d.Vec3{Y: 1.5, Z: -8}, Loudness: 1})
	// 3. Behind 2 walls: dist=12, effective reach=20*0.25=5 -> muffled / inaudible (12 > 5).
	sys.PostNoise(perception3d.Noise{Source: 12, Team: teamIntrude, Pos: math3d.Vec3{Y: 1.5, Z: -12}, Loudness: 1})
	// 4. Behind 2 walls but loud (Loudness=4): dist=12, effective reach=80*0.25=20 -> heard with strength = 1 - 12/20 = 0.4.
	sys.PostNoise(perception3d.Noise{Source: 13, Team: teamIntrude, Pos: math3d.Vec3{Y: 1.5, Z: -12}, Loudness: 4})
	sys.Step(step, nil)

	if m, ok := g.Memory(10); !ok || !(math.Abs(float64(m.Strength)-0.8) <= 1e-5) {
		t.Fatalf("open noise = %+v %v", m, ok)
	}
	if m, ok := g.Memory(11); !ok || !(math.Abs(float64(m.Strength)-0.2) <= 1e-5) {
		t.Fatalf("1-wall noise = %+v %v", m, ok)
	}
	if _, ok := g.Memory(12); ok {
		t.Fatal("2-wall quiet noise should be muffled")
	}
	if m, ok := g.Memory(13); !ok || !(math.Abs(float64(m.Strength)-0.4) <= 1e-5) {
		t.Fatalf("2-wall loud noise = %+v %v", m, ok)
	}

	// Custom SoundOcclusion clamping for invalid/NaN/out-of-range values.
	g.Clear()
	cases := []struct {
		ret  float32
		want bool
		str  float64
	}{
		{float32(math.NaN()), false, 0},
		{-0.5, false, 0},
		{0, false, 0},
		{2.5, true, 0.5},                  // clamped to 1.0 -> dist=10 / reach=20 => 0.5
		{float32(math.Inf(1)), true, 0.5}, // clamped to 1.0
		{float32(math.Inf(-1)), false, 0},
	}
	for i, tc := range cases {
		g.Clear()
		sys.SoundOcclusion = func(_, _ math3d.Vec3) float32 { return tc.ret }
		sys.PostNoise(perception3d.Noise{Source: ai.StimulusID(100 + i), Team: teamIntrude, Pos: math3d.Vec3{Y: 1.5, Z: -10}, Loudness: 1})
		sys.Step(step, nil)
		m, ok := g.Memory(ai.StimulusID(100 + i))
		if ok != tc.want || (ok && !(math.Abs(float64(m.Strength)-tc.str) <= 1e-5)) {
			t.Fatalf("case %d (ret=%v): got (%+v, %v), want heard=%v str=%v", i, tc.ret, m, ok, tc.want, tc.str)
		}
	}

	// Per-hit material transmission and ExcludeBodies, plus nil world safety.
	g.Clear()
	sys.SoundOcclusion = perception3d.PhysicsSoundOcclusionWithConfig(w, perception3d.SoundOcclusionConfig{
		Layers:         layerWalls,
		IgnoreTriggers: true,
		ExcludeBodies:  []int{wall1.ID},
		HitTransmission: func(hit physics3d.RaycastHit) float32 {
			if hit.Body != nil && hit.Body.ID == wall2.ID {
				return 0.75
			}
			return 0.1
		},
	})
	// wall1 is excluded, so only wall2 (0.75) applies -> reach = 15, dist = 12 -> strength = 1 - 12/15 = 0.2.
	sys.PostNoise(perception3d.Noise{Source: 200, Team: teamIntrude, Pos: math3d.Vec3{Y: 1.5, Z: -12}, Loudness: 1})
	sys.Step(step, nil)
	if m, ok := g.Memory(200); !ok || !(math.Abs(float64(m.Strength)-0.2) <= 1e-5) {
		t.Fatalf("material/exclude noise = %+v %v", m, ok)
	}
	if tr := perception3d.PhysicsSoundOcclusion(nil, 0, 0)(math3d.Vec3{}, math3d.Vec3{Z: -5}); tr != 1 {
		t.Fatalf("nil world transmission = %v, want 1", tr)
	}
}

func TestMultiPointLOSAndBodyExclusions(t *testing.T) {
	w := physics3d.NewWorld()
	// Observer collider centered at guard body (0, 1, 0), target collider at (0, 1, -10), all on LayerAll.
	guardBody := w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 1, Z: 0.5}}), physics3d.Vec3{Y: 1}))
	targetBody := w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 1, Z: 0.5}}), physics3d.Vec3{Y: 1, Z: -10}))
	// Waist-high half-cover at z=-5 spanning Y in [0, 1.1].
	halfCover := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 3, Y: 0.55, Z: 0.25}}), physics3d.Vec3{Y: 0.55, Z: -5})
	w.AddBody(halfCover)
	// Trigger box in front of the guard (must not block sight when IgnoreTriggers is true).
	trig := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 3, Y: 3, Z: 0.25}}), physics3d.Vec3{Y: 1.5, Z: -2})
	trig.IsTrigger = true
	w.AddBody(trig)

	g := &perception3d.Perception{
		Self:        1,
		BodyID:      guardBody.ID,
		Team:        teamGuards,
		Forward:     math3d.Vec3{Z: -1},
		EyeOffset:   math3d.Vec3{Y: 1.6},
		Sight:       ai.SightConfig{Range: 30, HalfAngle: float32(math.Pi / 3)},
		ForgetAfter: time.Second,
	}
	target := perception3d.Target{
		ID:     10,
		BodyID: targetBody.ID,
		Team:   teamIntrude,
		Pos:    math3d.Vec3{Z: -10}, // feet position
		SampleOffsets: []math3d.Vec3{
			{Y: 0.2}, // feet: blocked by half-cover
			{Y: 0.7}, // waist: blocked by half-cover
			{Y: 1.7}, // head: peeks above half-cover!
		},
	}

	// Single-point PhysicsLineOfSight without exclusions hits the observer's own collider and half-cover.
	legacySys := perception3d.System{LineOfSight: perception3d.PhysicsLineOfSight(w, 0)}
	gLegacy := *g
	legacySys.Add(&gLegacy)
	legacySys.Step(step, []perception3d.Target{{ID: 10, Team: teamIntrude, Pos: math3d.Vec3{Y: 0.5, Z: -10}}})
	if gLegacy.Sees(10) {
		t.Fatal("legacy single-point LOS without exclusions should be blocked")
	}

	// Multi-point LOS + automatic self/target body exclusion detects the peeking head.
	sys := perception3d.System{
		LineOfSightContext: perception3d.PhysicsLineOfSightContext(w, perception3d.PhysicsLOSOptions{
			IgnoreTriggers: true,
		}),
	}
	sys.Add(g)
	sys.Step(step, []perception3d.Target{target})
	if !g.Sees(10) {
		t.Fatal("multi-point LOS with self/target body exclusion failed to detect peeking target")
	}

	// System-level default SampleOffsets apply when Target.SampleOffsets is empty.
	sys.SampleOffsets = target.SampleOffsets
	targetDefault := target
	targetDefault.SampleOffsets = nil
	sys.Step(step, []perception3d.Target{targetDefault})
	if !g.Sees(10) {
		t.Fatal("system-level default SampleOffsets failed to detect peeking target")
	}

	// Standalone PhysicsLineOfSightWithOptions works with System.LineOfSight as well.
	optSys := perception3d.System{
		LineOfSight: perception3d.PhysicsLineOfSightWithOptions(w, perception3d.PhysicsLOSOptions{
			SampleOffsets:  target.SampleOffsets,
			ExcludeBodies:  []int{guardBody.ID, targetBody.ID},
			IgnoreTriggers: true,
		}),
	}
	gOpt := *g
	gOpt.Clear()
	optSys.Add(&gOpt)
	optSys.Step(step, []perception3d.Target{{ID: 10, Team: teamIntrude, Pos: target.Pos}})
	if !gOpt.Sees(10) {
		t.Fatal("PhysicsLineOfSightWithOptions failed to detect peeking target")
	}

	// Full-height cover blocks all three probes.
	fullCover := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 3, Y: 1.5, Z: 0.25}}), physics3d.Vec3{Y: 1.5, Z: -6})
	w.AddBody(fullCover)
	sys.Step(step, []perception3d.Target{target})
	if g.Sees(10) {
		t.Fatal("full-height cover should block all sample probes")
	}

	// Spatial hash path (>16 targets) with SampleOffsets: target center is beyond Range, probe offset reaches inside Range.
	var gridSys perception3d.System
	gGrid := &perception3d.Perception{
		Self:        1,
		Team:        teamGuards,
		Forward:     math3d.Vec3{Z: -1},
		Sight:       ai.SightConfig{Range: 10, HalfAngle: float32(math.Pi / 3)},
		ForgetAfter: time.Second,
	}
	gridSys.Add(gGrid)
	var many []perception3d.Target
	for i := range 25 {
		many = append(many, perception3d.Target{ID: ai.StimulusID(100 + i), Team: teamIntrude, Pos: math3d.Vec3{X: float32(i * 3), Z: -50}})
	}
	many = append(many, perception3d.Target{
		ID:            999,
		Team:          teamIntrude,
		Pos:           math3d.Vec3{Z: -11.5}, // center outside range 10
		SampleOffsets: []math3d.Vec3{{Z: 2}}, // probe at Z=-9.5 inside range 10!
	})
	gridSys.Step(step, many)
	if !gGrid.Sees(999) {
		t.Fatal("spatial grid missed target whose sample offset enters Sight.Range")
	}

	// Nil world safety for all LOS builders.
	if !perception3d.PhysicsLineOfSight(nil, 0)(math3d.Vec3{}, math3d.Vec3{Z: -5}) {
		t.Fatal("PhysicsLineOfSight(nil) should return true")
	}
	if !perception3d.PhysicsLineOfSightWithOptions(nil, perception3d.PhysicsLOSOptions{})(math3d.Vec3{}, math3d.Vec3{Z: -5}) {
		t.Fatal("PhysicsLineOfSightWithOptions(nil) should return true")
	}
	if !perception3d.PhysicsLineOfSightContext(nil, perception3d.PhysicsLOSOptions{})(perception3d.LOSQuery{}) {
		t.Fatal("PhysicsLineOfSightContext(nil) should return true")
	}
}

func TestDamageAndTouchSenses(t *testing.T) {
	if ai.SenseDamage.String() != "damage" || ai.SenseTouch.String() != "touch" {
		t.Fatalf("Sense strings: %q %q", ai.SenseDamage.String(), ai.SenseTouch.String())
	}
	g1 := &perception3d.Perception{
		Self:        1,
		Team:        teamGuards,
		Pos:         math3d.Vec3{X: 0, Y: 0, Z: 0},
		EyeOffset:   math3d.Vec3{Y: 1.5},
		Damage:      ai.DamageConfig{MinAmount: 5, ReferenceAmount: 50},
		Touch:       ai.TouchConfig{Range: 2},
		ForgetAfter: time.Second,
	}
	g2 := &perception3d.Perception{
		Self:        2,
		Team:        teamGuards,
		Pos:         math3d.Vec3{X: 10, Y: 0, Z: 0},
		Touch:       ai.TouchConfig{Range: 2},
		ForgetAfter: time.Second,
	}
	var sys perception3d.System
	sys.Add(g1)
	sys.Add(g2)

	// Damage: below MinAmount ignored, self-damage ignored, valid damage scales strength (25/50 = 0.5).
	sys.PostDamage(perception3d.Damage{Victim: 1, Attacker: 10, Team: teamIntrude, Pos: math3d.Vec3{Z: 8}, Amount: 4})
	sys.PostDamage(perception3d.Damage{Victim: 1, Attacker: 1, Team: teamIntrude, Pos: math3d.Vec3{Z: 8}, Amount: 25})
	sys.PostDamage(perception3d.Damage{Victim: 1, Attacker: 10, Team: teamIntrude, Pos: math3d.Vec3{Z: 8}, Amount: 25})
	// Direction-only damage (Pos is zero -> Eye + normalize(Direction)).
	sys.PostDamage(perception3d.Damage{Victim: 1, Attacker: 11, Team: teamIntrude, Direction: math3d.Vec3{X: 0, Y: 0, Z: 4}, Amount: 50})
	// Invalid/NaN damage ignored.
	sys.PostDamage(perception3d.Damage{Victim: 1, Attacker: 12, Team: teamIntrude, Pos: math3d.Vec3{X: float32(math.NaN())}, Amount: 50})
	sys.PostDamage(perception3d.Damage{Victim: 1, Attacker: 13, Team: teamIntrude, Direction: math3d.Vec3{X: float32(math.NaN())}, Amount: 50})
	sys.PostDamage(perception3d.Damage{Victim: 1, Attacker: 14, Team: teamIntrude, Pos: math3d.Vec3{Z: 5}, Amount: float32(math.NaN())})

	// Touch: targeted contact on g2, broadcast proximity near g1 only.
	sys.PostTouch(perception3d.Touch{Observer: 2, Source: 20, Team: teamIntrude, Pos: math3d.Vec3{X: 10, Z: 1}})
	sys.PostTouch(perception3d.Touch{Observer: 0, Source: 21, Team: teamIntrude, Pos: math3d.Vec3{X: 1.5, Z: 0}})
	sys.Step(step, nil)

	if m, ok := g1.Memory(10); !ok || m.Sense != ai.SenseDamage || m.Pos != (math3d.Vec3{Z: 8}) || !(math.Abs(float64(m.Strength)-0.5) <= 1e-5) {
		t.Fatalf("damage 10 = %+v %v", m, ok)
	}
	if m, ok := g1.Memory(11); !ok || m.Sense != ai.SenseDamage || m.Pos != (math3d.Vec3{Y: 1.5, Z: 1}) || m.Strength != 1 {
		t.Fatalf("direction damage 11 = %+v %v", m, ok)
	}
	for _, badID := range []ai.StimulusID{1, 12, 13, 14} {
		if _, ok := g1.Memory(badID); ok {
			t.Fatalf("unexpected damage memory for %d", badID)
		}
	}
	if _, ok := g2.Memory(10); ok {
		t.Fatal("g2 should not receive damage targeted at g1")
	}
	if m, ok := g2.Memory(20); !ok || m.Sense != ai.SenseTouch || m.Strength != 1 {
		t.Fatalf("targeted touch 20 = %+v %v", m, ok)
	}
	if m, ok := g1.Memory(21); !ok || m.Sense != ai.SenseTouch || m.Strength != 1 {
		t.Fatalf("proximity touch 21 on g1 = %+v %v", m, ok)
	}
	if _, ok := g2.Memory(21); ok {
		t.Fatal("g2 is beyond Touch.Range for touch 21")
	}

	// Sight wins over damage and touch when target is already Visible.
	g1.Sight = ai.SightConfig{Range: 30, HalfAngle: math.Pi}
	sys.PostDamage(perception3d.Damage{Victim: 1, Attacker: 30, Team: teamIntrude, Pos: math3d.Vec3{X: 99}, Amount: 40})
	sys.PostTouch(perception3d.Touch{Observer: 1, Source: 30, Team: teamIntrude, Pos: math3d.Vec3{X: 88}})
	sys.Step(step, []perception3d.Target{{ID: 30, Team: teamIntrude, Pos: math3d.Vec3{Z: -5}, Vel: math3d.Vec3{X: 3}}})
	if m, ok := g1.Memory(30); !ok || !m.Visible || m.Sense != ai.SenseSight || m.Pos != (math3d.Vec3{Z: -5}) || m.Vel != (math3d.Vec3{X: 3}) {
		t.Fatalf("sight should win over damage/touch: %+v %v", m, ok)
	}
}

func TestMemoryPredictedPos(t *testing.T) {
	g := guard()
	var sys perception3d.System
	sys.Add(g)

	target := perception3d.Target{ID: 10, Team: teamIntrude, Pos: math3d.Vec3{X: 1, Y: 1.5, Z: -10}, Vel: math3d.Vec3{X: 4, Y: 0, Z: -2}}
	sys.Step(step, []perception3d.Target{target})
	m, _ := g.Memory(10)
	if got := m.PredictedPos(0); got != target.Pos {
		t.Fatalf("visible PredictedPos(0) = %v, want %v", got, target.Pos)
	}
	if got, want := m.PredictedPos(500*time.Millisecond), (math3d.Vec3{X: 3, Y: 1.5, Z: -11}); got != want {
		t.Fatalf("visible PredictedPos(500ms) = %v, want %v", got, want)
	}
	if got := m.PredictedPos(-time.Second); got != target.Pos {
		t.Fatalf("negative horizon PredictedPos = %v, want %v", got, target.Pos)
	}

	// Target leaves sight for 500ms -> Age == 500ms; PredictedPos(0) predicts current position, PredictedPos(500ms) adds 500ms more.
	sys.Step(500*time.Millisecond, nil)
	m, _ = g.Memory(10)
	if got, want := m.PredictedPos(0), (math3d.Vec3{X: 3, Y: 1.5, Z: -11}); got != want {
		t.Fatalf("aged PredictedPos(0) = %v, want %v", got, want)
	}
	if got, want := m.PredictedPos(500*time.Millisecond), (math3d.Vec3{X: 5, Y: 1.5, Z: -12}); got != want {
		t.Fatalf("aged PredictedPos(500ms) = %v, want %v", got, want)
	}

	// Zero velocity, non-finite velocity, negative age, and overflow guard.
	zeroVel := perception3d.Memory{Pos: math3d.Vec3{X: 2, Y: 3, Z: 4}, Age: time.Second}
	if got := zeroVel.PredictedPos(time.Second); got != zeroVel.Pos {
		t.Fatalf("zero vel PredictedPos = %v, want %v", got, zeroVel.Pos)
	}
	nanVel := perception3d.Memory{Pos: math3d.Vec3{X: 2}, Vel: math3d.Vec3{X: float32(math.NaN())}, Age: time.Second}
	if got := nanVel.PredictedPos(time.Second); got != nanVel.Pos {
		t.Fatalf("NaN vel PredictedPos = %v, want %v", got, nanVel.Pos)
	}
	overflow := perception3d.Memory{Pos: math3d.Vec3{X: 1}, Vel: math3d.Vec3{X: math.MaxFloat32}, Age: time.Hour}
	if got := overflow.PredictedPos(time.Hour); got != overflow.Pos {
		t.Fatalf("overflow PredictedPos = %v, want %v", got, overflow.Pos)
	}
}

func TestShareStimuliImmediateDelayedAndSquad(t *testing.T) {
	makeGuard := func(id ai.StimulusID, team ai.Team, x float32) *perception3d.Perception {
		return &perception3d.Perception{
			Self:        id,
			Team:        team,
			Pos:         math3d.Vec3{X: x},
			Forward:     math3d.Vec3{Z: -1},
			Sight:       ai.SightConfig{Range: 20, HalfAngle: float32(math.Pi / 4)},
			ForgetAfter: time.Second,
		}
	}
	gA := makeGuard(1, teamGuards, 0)
	gB := makeGuard(2, teamGuards, 10)
	gC := makeGuard(3, teamGuards, 20)
	gEnemy := makeGuard(4, teamIntrude, 5)
	gB.Sight = ai.SightConfig{}
	gC.Sight = ai.SightConfig{}
	gEnemy.Sight = ai.SightConfig{}

	var sys perception3d.System
	sys.Add(gA)
	sys.Add(gB)
	sys.Add(gC)
	sys.Add(gEnemy)

	// Only gA sees intruder 50.
	sys.Step(step, []perception3d.Target{{ID: 50, Team: teamIntrude, Pos: math3d.Vec3{Z: -10}, Vel: math3d.Vec3{X: 2}}})
	if !gA.Sees(50) || len(gB.Memories()) != 0 || len(gC.Memories()) != 0 {
		t.Fatal("initial sight setup mismatch")
	}

	// Immediate ShareStimuli with Radius 12: reaches gB (dist 10), does NOT cascade to gC (dist 20), does NOT reach hostile gEnemy.
	delivered := sys.ShareStimuli(ai.ShareConfig{Radius: 12, StrengthScale: 0.8})
	if delivered != 1 {
		t.Fatalf("delivered = %d, want 1", delivered)
	}
	mB, ok := gB.Memory(50)
	if !ok || mB.Visible || mB.Pos != (math3d.Vec3{Z: -10}) || mB.Vel != (math3d.Vec3{X: 2}) || !(math.Abs(float64(mB.Strength)-0.8) <= 1e-5) {
		t.Fatalf("gB shared memory = %+v %v", mB, ok)
	}
	if len(gB.Events()) != 1 || gB.Events()[0].Kind != ai.EventGained {
		t.Fatalf("gB events = %+v", gB.Events())
	}
	if _, ok := gC.Memory(50); ok {
		t.Fatal("single ShareStimuli call must not cascade multi-hop to gC")
	}
	if _, ok := gEnemy.Memory(50); ok {
		t.Fatal("ShareStimuli must not share with hostile agents")
	}

	// Repeated ShareStimuli after target leaves must not refresh stale memories, inflate base, or spam EventUpdated.
	// On i == 0, gB forwards 1 hop to gC (dist 10); for every subsequent step (i >= 1), delivered must be 0 across all agents.
	prevStrB := mB.Strength
	for i := range 65 {
		sys.Step(step, nil)
		gotDelivered := sys.ShareStimuli(ai.ShareConfig{Radius: 12, StrengthScale: 0.8})
		if i == 0 {
			if gotDelivered != 1 {
				t.Fatalf("step 0: expected 1 hop gB->gC, got delivered=%d", gotDelivered)
			}
			if _, ok := gC.Memory(50); !ok {
				t.Fatal("step 0: gC did not receive 2nd-hop share from gB")
			}
		} else if gotDelivered != 0 {
			t.Fatalf("step %d: repeated ShareStimuli delivered %d, want 0", i, gotDelivered)
		}
		for _, p := range []*perception3d.Perception{gA, gB, gC} {
			for _, ev := range p.Events() {
				if ev.Kind == ai.EventUpdated {
					t.Fatalf("step %d: unexpected EventUpdated on agent %d from repeated ShareStimuli: %+v", i, p.Self, ev)
				}
			}
		}
		if cur, ok := gB.Memory(50); ok {
			if !(cur.Strength <= prevStrB+1e-6) {
				t.Fatalf("step %d: gB strength inflated from %v to %v", i, prevStrB, cur.Strength)
			}
			prevStrB = cur.Strength
		}
	}
	if len(gA.Memories()) != 0 || len(gB.Memories()) != 0 || len(gC.Memories()) != 0 {
		t.Fatalf("memories failed to expire under repeated ShareStimuli: A=%+v B=%+v C=%+v", gA.Memories(), gB.Memories(), gC.Memories())
	}

	// Delayed propagation (Delay=250ms) and Squad filtering.
	sq := ai.NewSquad(1, 1, 2) // excludes gC (ID 3)
	sys.Step(step, []perception3d.Target{{ID: 60, Team: teamIntrude, Pos: math3d.Vec3{Z: -8}}})
	queued := sys.ShareStimuliFrom(gA, ai.ShareConfig{Radius: 30, Delay: 250 * time.Millisecond, StrengthScale: 0.75, Squad: sq})
	if queued != 1 {
		t.Fatalf("queued = %d, want 1 (squad member gB only)", queued)
	}
	if _, ok := gB.Memory(60); ok {
		t.Fatal("delayed share delivered too early")
	}
	sys.Step(100*time.Millisecond, nil)
	if _, ok := gB.Memory(60); ok {
		t.Fatal("delayed share delivered at 100ms < 250ms")
	}
	sys.Step(150*time.Millisecond, nil)
	mB, ok = gB.Memory(60)
	if !ok || !(math.Abs(float64(mB.Strength)-0.75) <= 1e-5) {
		t.Fatalf("delayed share at 250ms = %+v %v", mB, ok)
	}
	if _, ok := gC.Memory(60); ok {
		t.Fatal("non-squad member gC received squad-scoped share")
	}

	// Removing an agent drops any in-flight delayed shares for it.
	sys.Step(step, []perception3d.Target{{ID: 70, Team: teamIntrude, Pos: math3d.Vec3{Z: -8}}})
	sys.ShareStimuliFrom(gA, ai.ShareConfig{Radius: 30, Delay: 200 * time.Millisecond})
	sys.Remove(gB)
	sys.Add(gB)
	sys.Step(250*time.Millisecond, nil)
	if _, ok := gB.Memory(70); ok {
		t.Fatal("removed-and-readded agent should not receive dropped pending share")
	}
}

func TestParityFeaturesDeterminism(t *testing.T) {
	run := func() []string {
		w := physics3d.NewWorld()
		wall := physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 3, Y: 0.6, Z: 0.25}}), physics3d.Vec3{Y: 0.6, Z: -6})
		wall.Layer = layerWalls
		w.AddBody(wall)
		g1Body := w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.9, Z: 0.4}}), physics3d.Vec3{Y: 0.9}))
		tgtBody := w.AddBody(physics3d.NewStaticBody(physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.4, Y: 0.9, Z: 0.4}}), physics3d.Vec3{Y: 0.9, Z: -12}))

		g1 := &perception3d.Perception{
			Self: 1, BodyID: g1Body.ID, Team: teamGuards,
			Forward: math3d.Vec3{Z: -1}, EyeOffset: math3d.Vec3{Y: 1.6},
			Sight:       ai.SightConfig{Range: 25, HalfAngle: float32(math.Pi / 3), VerticalHalfAngle: float32(math.Pi / 6)},
			Hearing:     ai.HearingConfig{Range: 25},
			Touch:       ai.TouchConfig{Range: 2},
			ForgetAfter: 2 * time.Second,
		}
		g2 := &perception3d.Perception{
			Self: 2, Team: teamGuards, Pos: math3d.Vec3{X: 8},
			Forward: math3d.Vec3{Z: -1}, EyeOffset: math3d.Vec3{Y: 1.6},
			ForgetAfter: 2 * time.Second,
		}
		sys := perception3d.System{
			LineOfSightContext: perception3d.PhysicsLineOfSightContext(w, perception3d.PhysicsLOSOptions{IgnoreTriggers: true}),
			SoundOcclusion:     perception3d.PhysicsSoundOcclusion(w, layerWalls, 0.6),
			SampleOffsets:      []math3d.Vec3{{Y: 0.2}, {Y: 1.7}},
		}
		sys.Add(g1)
		sys.Add(g2)

		var log []string
		for frame := 1; frame <= 20; frame++ {
			if frame == 2 {
				sys.PostNoise(perception3d.Noise{Source: 90, Team: teamIntrude, Pos: math3d.Vec3{Y: 1.6, Z: -10}, Loudness: 1})
			}
			if frame == 4 {
				sys.PostDamage(perception3d.Damage{Victim: 1, Attacker: 91, Team: teamIntrude, Direction: math3d.Vec3{X: -1}, Amount: 15})
			}
			if frame == 5 {
				sys.PostTouch(perception3d.Touch{Observer: 2, Source: 92, Team: teamIntrude, Pos: math3d.Vec3{X: 8.5}})
			}
			var targets []perception3d.Target
			if frame <= 6 {
				targets = []perception3d.Target{{
					ID: 80, BodyID: tgtBody.ID, Team: teamIntrude,
					Pos: math3d.Vec3{X: float32(frame) * 0.5, Z: -12},
					Vel: math3d.Vec3{X: 3},
				}}
			}
			sys.Step(50*time.Millisecond, targets)
			if frame == 3 {
				sys.ShareStimuli(ai.ShareConfig{Radius: 15, Delay: 150 * time.Millisecond, StrengthScale: 0.8})
			}
			for gi, g := range []*perception3d.Perception{g1, g2} {
				for _, ev := range g.Events() {
					pred := ev.Memory.PredictedPos(100 * time.Millisecond)
					log = append(log, fmt.Sprintf("f%d g%d %s %s id=%d pos=%.2f,%.2f,%.2f pred=%.2f str=%.3f",
						frame, gi, ev.Kind, ev.Memory.Sense, ev.Memory.ID,
						ev.Memory.Pos.X, ev.Memory.Pos.Y, ev.Memory.Pos.Z, pred.X, ev.Memory.Strength))
				}
			}
		}
		return log
	}
	a, b := run(), run()
	if len(a) < 5 || !reflect.DeepEqual(a, b) {
		t.Fatalf("parity determinism mismatch:\n%v\n%v", a, b)
	}
}

func TestShareStimuliDelayedEchoLoopMovingTargetAndOrder(t *testing.T) {
	makeAgent := func(id ai.StimulusID, x float32, canSee bool) *perception3d.Perception {
		p := &perception3d.Perception{
			Self:        id,
			Team:        teamGuards,
			Pos:         math3d.Vec3{X: x},
			Forward:     math3d.Vec3{Z: -1},
			ForgetAfter: time.Second,
		}
		if canSee {
			p.Sight = ai.SightConfig{Range: 30, HalfAngle: math.Pi / 2}
		}
		return p
	}

	// 1. Repeated delayed ShareStimuli between A and B must not create an echo loop and must expire cleanly.
	t.Run("delayed no echo loop", func(t *testing.T) {
		gA := makeAgent(1, 0, true)
		gB := makeAgent(2, 5, false)
		var sys perception3d.System
		sys.Add(gA)
		sys.Add(gB)

		sys.Step(50*time.Millisecond, []perception3d.Target{{ID: 10, Team: teamIntrude, Pos: math3d.Vec3{Z: -10}}})
		cfg := ai.ShareConfig{Radius: 20, Delay: 100 * time.Millisecond, StrengthScale: 0.8}
		sys.ShareStimuli(cfg)

		gainedB := 0
		updatedCount := 0
		for range 30 {
			sys.Step(50*time.Millisecond, nil)
			for _, ev := range gA.Events() {
				if ev.Kind == ai.EventUpdated {
					updatedCount++
				}
			}
			for _, ev := range gB.Events() {
				if ev.Kind == ai.EventGained {
					gainedB++
				}
				if ev.Kind == ai.EventUpdated {
					updatedCount++
				}
			}
			sys.ShareStimuli(cfg)
		}
		if gainedB != 1 || updatedCount != 0 {
			t.Fatalf("gainedB=%d updatedCount=%d, want 1 and 0", gainedB, updatedCount)
		}
		if len(gA.Memories()) != 0 || len(gB.Memories()) != 0 {
			t.Fatalf("delayed memories failed to expire: A=%+v B=%+v", gA.Memories(), gB.Memories())
		}
	})

	// 2. Consecutive delayed updates for a moving target arriving within the Delay window both apply and preserve transit age for PredictedPos.
	t.Run("consecutive delayed moving target", func(t *testing.T) {
		gA := makeAgent(1, 0, true)
		gB := makeAgent(2, 5, false)
		var sys perception3d.System
		sys.Add(gA)
		sys.Add(gB)

		cfg := ai.ShareConfig{Radius: 20, Delay: 200 * time.Millisecond, StrengthScale: 0.8}
		vel := math3d.Vec3{X: 10}
		sys.Step(50*time.Millisecond, []perception3d.Target{{ID: 10, Team: teamIntrude, Pos: math3d.Vec3{X: 0, Z: -10}, Vel: vel}})
		sys.ShareStimuliFrom(gA, cfg)

		sys.Step(50*time.Millisecond, []perception3d.Target{{ID: 10, Team: teamIntrude, Pos: math3d.Vec3{X: 0.5, Z: -10}, Vel: vel}})
		sys.ShareStimuliFrom(gA, cfg)

		// Advance 150ms -> t=200ms after first share: first update arrives with Age=200ms.
		sys.Step(150*time.Millisecond, nil)
		m1, ok := gB.Memory(10)
		if !ok || m1.Pos.X != 0 || m1.Age != 200*time.Millisecond {
			t.Fatalf("first delayed arrival = %+v %v", m1, ok)
		}
		// PredictedPos(0) must account for the 200ms transit age: 0 + 10*0.2 = 2.0.
		if pred := m1.PredictedPos(0); !(math.Abs(float64(pred.X)-2.0) <= 1e-5) {
			t.Fatalf("first arrival PredictedPos(0) = %v, want X=2", pred)
		}

		// Advance 50ms -> t=200ms after second share: second update arrives and updates Pos to 0.5!
		sys.Step(50*time.Millisecond, nil)
		m2, ok := gB.Memory(10)
		if !ok || m2.Pos.X != 0.5 || m2.Age != 200*time.Millisecond {
			t.Fatalf("second delayed arrival = %+v %v, want Pos.X=0.5 Age=200ms", m2, ok)
		}
		if len(gB.Events()) != 1 || gB.Events()[0].Kind != ai.EventUpdated {
			t.Fatalf("second arrival events = %+v, want single EventUpdated", gB.Events())
		}
	})

	// 3. Stale-then-fresh and fresh-then-stale same-step delayed shares converge identically to the fresher memory.
	t.Run("same-step stale vs fresh order independence", func(t *testing.T) {
		runOrder := func(freshFirst bool) perception3d.Memory {
			gStale := makeAgent(1, 0, true)
			gFresh := makeAgent(2, 2, true)
			gRecv := makeAgent(3, 4, false)
			var sys perception3d.System
			if freshFirst {
				sys.Add(gFresh)
				sys.Add(gStale)
			} else {
				sys.Add(gStale)
				sys.Add(gFresh)
			}
			sys.Add(gRecv)

			// Step 1: only gStale sees target at X=1.
			gFresh.Sight = ai.SightConfig{}
			sys.Step(50*time.Millisecond, []perception3d.Target{{ID: 10, Team: teamIntrude, Pos: math3d.Vec3{X: 1, Z: -10}}})
			// Wait 300ms so gStale's memory ages to 300ms, then gFresh sees target at X=9 (Age=0).
			sys.Step(300*time.Millisecond, nil)
			gStale.Sight = ai.SightConfig{}
			gFresh.Sight = ai.SightConfig{Range: 30, HalfAngle: math.Pi / 2}
			sys.Step(50*time.Millisecond, []perception3d.Target{{ID: 10, Team: teamIntrude, Pos: math3d.Vec3{X: 9, Z: -10}}})

			// Both share with the same Delay so both arrive on the same step.
			sys.ShareStimuli(ai.ShareConfig{Radius: 20, Delay: 100 * time.Millisecond})
			sys.Step(100*time.Millisecond, nil)
			m, ok := gRecv.Memory(10)
			if !ok {
				t.Fatal("receiver missing memory")
			}
			return m
		}
		a := runOrder(false)
		b := runOrder(true)
		if a.Pos.X != 9 || b.Pos.X != 9 || a.Age != 100*time.Millisecond || b.Age != 100*time.Millisecond {
			t.Fatalf("order mismatch: staleFirst=%+v freshFirst=%+v", a, b)
		}
	})

	// 4. Delayed share whose srcAge >= ForgetAfter on arrival is rejected (no resurrection of expired intel).
	t.Run("expired in-flight share rejected", func(t *testing.T) {
		gA := makeAgent(1, 0, true)
		gB := makeAgent(2, 5, false)
		gB.ForgetAfter = 300 * time.Millisecond
		var sys perception3d.System
		sys.Add(gA)
		sys.Add(gB)

		sys.Step(50*time.Millisecond, []perception3d.Target{{ID: 10, Team: teamIntrude, Pos: math3d.Vec3{Z: -10}}})
		sys.Step(200*time.Millisecond, nil) // gA.Age == 200ms
		sys.ShareStimuliFrom(gA, ai.ShareConfig{Radius: 20, Delay: 150 * time.Millisecond})
		// On arrival, srcAge = 200ms + 150ms = 350ms >= gB.ForgetAfter (300ms).
		sys.Step(150*time.Millisecond, nil)
		if _, ok := gB.Memory(10); ok {
			t.Fatal("expired in-flight delayed share should have been rejected")
		}
	})

	// 5. Immediate ShareStimuli precedence: visible memory and fresher memory on receiver are never overwritten.
	t.Run("visible and fresher precedence", func(t *testing.T) {
		gStale := makeAgent(1, 0, true)
		gFresh := makeAgent(2, 5, true)
		var sys perception3d.System
		sys.Add(gStale)
		sys.Add(gFresh)

		// gStale sees target 10 at X=1, then loses sight for 200ms.
		gFresh.Sight = ai.SightConfig{}
		sys.Step(50*time.Millisecond, []perception3d.Target{{ID: 10, Team: teamIntrude, Pos: math3d.Vec3{X: 1, Z: -10}}})
		sys.Step(200*time.Millisecond, nil)

		// gFresh now actively sees target 10 at X=5 (Visible=true, Age=0).
		gStale.Sight = ai.SightConfig{}
		gFresh.Sight = ai.SightConfig{Range: 30, HalfAngle: math.Pi / 2}
		sys.Step(50*time.Millisecond, []perception3d.Target{{ID: 10, Team: teamIntrude, Pos: math3d.Vec3{X: 5, Z: -10}}})
		if d := sys.ShareStimuliFrom(gStale, ai.ShareConfig{Radius: 20}); d != 0 {
			t.Fatalf("stale share should not overwrite visible memory, delivered=%d", d)
		}
		if m, _ := gFresh.Memory(10); !m.Visible || m.Pos.X != 5 {
			t.Fatalf("visible memory altered: %+v", m)
		}

		// gFresh loses sight (Age=50ms < gStale.Age=300ms): stale share still must not overwrite fresher memory.
		sys.Step(50*time.Millisecond, nil)
		if d := sys.ShareStimuliFrom(gStale, ai.ShareConfig{Radius: 20}); d != 0 {
			t.Fatalf("stale share should not overwrite fresher memory, delivered=%d", d)
		}
		if m, _ := gFresh.Memory(10); m.Pos.X != 5 || m.Age != 50*time.Millisecond {
			t.Fatalf("fresher memory altered: %+v", m)
		}
	})
}

func TestReviewRegressionEdgeCases(t *testing.T) {
	// 1. dist == 0 (target at eye) with VerticalHalfAngle > 0, and pitched Forward with target directly along +orthoUp when VerticalHalfAngle >= π/2.
	t.Run("at-eye and pitched pole tolerance", func(t *testing.T) {
		g := &perception3d.Perception{
			Self:      1,
			Team:      teamGuards,
			EyeOffset: math3d.Vec3{Y: 1.5},
			Forward:   math3d.Vec3{Y: 0.6, Z: -0.8}, // pitched up
			Up:        math3d.Vec3{Y: 1},
			Sight: ai.SightConfig{
				Range:             30,
				HalfAngle:         float32(math.Pi / 6),
				VerticalHalfAngle: float32(math.Pi / 2),
			},
			ForgetAfter: time.Second,
		}
		var sys perception3d.System
		sys.Add(g)
		// orthoUp for Forward=(0, 0.6, -0.8), Up=(0, 1, 0) is (0, 0.8, 0.6).
		pole := math3d.Vec3{Y: 1.5 + 8, Z: 6}
		sys.Step(step, []perception3d.Target{
			{ID: 10, Team: teamIntrude, Pos: math3d.Vec3{Y: 1.5}}, // dist == 0 at eye
			{ID: 11, Team: teamIntrude, Pos: pole},                // directly along +orthoUp
		})
		if !g.Sees(10) || !g.Sees(11) {
			t.Fatalf("at-eye=%v pitched-pole=%v, want true true", g.Sees(10), g.Sees(11))
		}
	})

	// 2. DamageConfig.Disabled, TouchConfig.Disabled, and TouchConfig.Range == 0 (targeted accepted, broadcast ignored).
	t.Run("damage and touch config flags", func(t *testing.T) {
		gDis := &perception3d.Perception{
			Self:        1,
			Team:        teamGuards,
			Damage:      ai.DamageConfig{Disabled: true},
			Touch:       ai.TouchConfig{Disabled: true, Range: 10},
			ForgetAfter: time.Second,
		}
		gZeroTouch := &perception3d.Perception{
			Self:        2,
			Team:        teamGuards,
			Touch:       ai.TouchConfig{Range: 0},
			ForgetAfter: time.Second,
		}
		var sys perception3d.System
		sys.Add(gDis)
		sys.Add(gZeroTouch)

		sys.PostDamage(perception3d.Damage{Victim: 1, Attacker: 10, Team: teamIntrude, Pos: math3d.Vec3{Z: -3}, Amount: 50})
		sys.PostTouch(perception3d.Touch{Observer: 1, Source: 11, Team: teamIntrude, Pos: math3d.Vec3{Z: -1}})
		sys.PostTouch(perception3d.Touch{Observer: 2, Source: 12, Team: teamIntrude, Pos: math3d.Vec3{Z: -1}}) // targeted: accepted
		sys.PostTouch(perception3d.Touch{Observer: 0, Source: 13, Team: teamIntrude, Pos: math3d.Vec3{}})      // broadcast: ignored when Range==0
		sys.Step(step, nil)

		if len(gDis.Memories()) != 0 {
			t.Fatalf("disabled damage/touch still recorded memories: %+v", gDis.Memories())
		}
		if _, ok := gZeroTouch.Memory(12); !ok {
			t.Fatal("targeted touch should succeed with TouchConfig.Range == 0")
		}
		if _, ok := gZeroTouch.Memory(13); ok {
			t.Fatal("broadcast touch should be ignored with TouchConfig.Range == 0")
		}
	})

	// 3. SampleOffsets combined with positive Budget preserves round-robin and Candidates == Checks + Deferred.
	t.Run("SampleOffsets with budget", func(t *testing.T) {
		var probes int
		sys := perception3d.System{
			Budget:        2,
			SampleOffsets: []math3d.Vec3{{Y: 0.2}, {Y: 1.7}},
			LineOfSight: func(_, to math3d.Vec3) bool {
				probes++
				return to.Y > 1.0
			},
		}
		g := &perception3d.Perception{
			Self:        1,
			Team:        teamGuards,
			Forward:     math3d.Vec3{Z: -1},
			Sight:       ai.SightConfig{Range: 30, HalfAngle: math.Pi / 2},
			ForgetAfter: time.Second,
		}
		sys.Add(g)
		targets := []perception3d.Target{
			{ID: 10, Team: teamIntrude, Pos: math3d.Vec3{X: -2, Z: -10}},
			{ID: 11, Team: teamIntrude, Pos: math3d.Vec3{X: 0, Z: -10}},
			{ID: 12, Team: teamIntrude, Pos: math3d.Vec3{X: 2, Z: -10}},
			{ID: 13, Team: teamIntrude, Pos: math3d.Vec3{X: 4, Z: -10}},
		}
		sys.Step(step, targets)
		st := sys.Stats()
		if st.Candidates != 4 || st.Checks != 2 || st.Deferred != 2 || probes != 4 {
			t.Fatalf("step 1 stats=%+v probes=%d", st, probes)
		}
		sys.Step(step, targets)
		st = sys.Stats()
		if st.Candidates != 4 || st.Checks != 2 || st.Deferred != 2 {
			t.Fatalf("step 2 stats=%+v", st)
		}
		for _, tg := range targets {
			if !g.Sees(tg.ID) {
				t.Fatalf("target %d not seen after full budgeted round", tg.ID)
			}
		}
	})

	// 4. Compound trigger child handling, from == to, and non-finite guards on standalone LOS/SoundOcclusion closures.
	t.Run("compound trigger child and non-finite endpoints", func(t *testing.T) {
		w := physics3d.NewWorld()
		compound := physics3d.NewStaticBody(physics3d.CompoundShape(
			physics3d.CompoundChild{
				Shape:   physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 2, Z: 0.25}}),
				Offset:  physics3d.Vec3{X: 0, Y: 0, Z: 0},
				Trigger: true,
			},
			physics3d.CompoundChild{
				Shape:  physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 2, Z: 0.25}}),
				Offset: physics3d.Vec3{X: 5, Y: 0, Z: 0},
			},
		), physics3d.Vec3{Z: -5})
		w.AddBody(compound)

		trigFrom, trigTo := math3d.Vec3{X: 0, Z: 0}, math3d.Vec3{X: 0, Z: -10}
		solidFrom, solidTo := math3d.Vec3{X: 5, Z: 0}, math3d.Vec3{X: 5, Z: -10}

		losIgnore := perception3d.PhysicsLineOfSightWithOptions(w, perception3d.PhysicsLOSOptions{IgnoreTriggers: true})
		losKeep := perception3d.PhysicsLineOfSightWithOptions(w, perception3d.PhysicsLOSOptions{IgnoreTriggers: false})
		if !losIgnore(trigFrom, trigTo) || losIgnore(solidFrom, solidTo) {
			t.Fatalf("compound LOS IgnoreTriggers=true: trig=%v solid=%v", losIgnore(trigFrom, trigTo), losIgnore(solidFrom, solidTo))
		}
		if losKeep(trigFrom, trigTo) {
			t.Fatal("compound LOS IgnoreTriggers=false should be blocked by trigger child")
		}

		ctxIgnore := perception3d.PhysicsLineOfSightContext(w, perception3d.PhysicsLOSOptions{IgnoreTriggers: true})
		if !ctxIgnore(perception3d.LOSQuery{From: trigFrom, To: trigTo}) || ctxIgnore(perception3d.LOSQuery{From: solidFrom, To: solidTo}) {
			t.Fatal("compound LOSContext IgnoreTriggers=true mismatch")
		}

		occIgnore := perception3d.PhysicsSoundOcclusion(w, 0, 0.5)
		occKeep := perception3d.PhysicsSoundOcclusionWithConfig(w, perception3d.SoundOcclusionConfig{PerHitTransmission: 0.5, IgnoreTriggers: false})
		if got := occIgnore(trigFrom, trigTo); got != 1 {
			t.Fatalf("sound occlusion across compound trigger child = %v, want 1", got)
		}
		if got := occIgnore(solidFrom, solidTo); !(math.Abs(float64(got)-0.5) <= 1e-5) {
			t.Fatalf("sound occlusion across compound solid child = %v, want 0.5", got)
		}
		if got := occKeep(trigFrom, trigTo); !(math.Abs(float64(got)-0.5) <= 1e-5) {
			t.Fatalf("sound occlusion IgnoreTriggers=false across trigger child = %v, want 0.5", got)
		}
		if got := occIgnore(trigFrom, trigFrom); got != 1 {
			t.Fatalf("sound occlusion from == to = %v, want 1", got)
		}

		// Non-finite endpoints return false for LOS and 0 for SoundOcclusion (both real and nil worlds).
		nanVec := math3d.Vec3{X: float32(math.NaN())}
		infVec := math3d.Vec3{Z: float32(math.Inf(1))}
		for _, bad := range []math3d.Vec3{nanVec, infVec} {
			if perception3d.PhysicsLineOfSight(w, 0)(bad, trigTo) || perception3d.PhysicsLineOfSight(w, 0)(trigFrom, bad) {
				t.Fatalf("PhysicsLineOfSight accepted non-finite endpoint %v", bad)
			}
			if perception3d.PhysicsLineOfSight(nil, 0)(bad, trigTo) {
				t.Fatalf("PhysicsLineOfSight(nil) accepted non-finite endpoint %v", bad)
			}
			if losIgnore(bad, trigTo) || losIgnore(trigFrom, bad) {
				t.Fatalf("PhysicsLineOfSightWithOptions accepted non-finite endpoint %v", bad)
			}
			if ctxIgnore(perception3d.LOSQuery{From: bad, To: trigTo}) || ctxIgnore(perception3d.LOSQuery{From: trigFrom, To: bad}) {
				t.Fatalf("PhysicsLineOfSightContext accepted non-finite endpoint %v", bad)
			}
			if occIgnore(bad, trigTo) != 0 || occIgnore(trigFrom, bad) != 0 {
				t.Fatalf("PhysicsSoundOcclusion accepted non-finite endpoint %v", bad)
			}
			if perception3d.PhysicsSoundOcclusion(nil, 0, 0.5)(bad, trigTo) != 0 {
				t.Fatalf("PhysicsSoundOcclusion(nil) accepted non-finite endpoint %v", bad)
			}
		}
	})
}
