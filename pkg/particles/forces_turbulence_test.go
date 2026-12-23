package particles

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestGravityMultiplier2D(t *testing.T) {
	e := &Emitter{
		GravityX:      10,
		GravityY:      20,
		GravityScale:  0.5,
		WorldGravityX: 100,
		WorldGravityY: 980,
		LifetimeMin:   2 * time.Second,
		LifetimeMax:   2 * time.Second,
		Seed:          7,
	}
	e.Burst(1)
	dt := time.Second / 10
	e.Update(dt)
	ps := e.Particles()
	if len(ps) != 1 {
		t.Fatalf("got %d particles, want 1", len(ps))
	}
	wantVX := float32((10 + 0.5*100) * 0.1)
	wantVY := float32((20 + 0.5*980) * 0.1)
	if math.Abs(float64(ps[0].VX-wantVX)) > 1e-4 || math.Abs(float64(ps[0].VY-wantVY)) > 1e-4 {
		t.Fatalf("vel = (%v, %v), want (%v, %v)", ps[0].VX, ps[0].VY, wantVX, wantVY)
	}

	// GravityScale 0 ignores world gravity completely.
	e0 := &Emitter{
		GravityY:      30,
		WorldGravityY: 980,
		LifetimeMin:   2 * time.Second,
		LifetimeMax:   2 * time.Second,
		Seed:          7,
	}
	e0.Burst(1)
	e0.Update(dt)
	if got := e0.Particles()[0].VY; math.Abs(float64(got-3.0)) > 1e-4 {
		t.Fatalf("GravityScale=0 VY = %v, want 3.0", got)
	}
}

func TestGravityMultiplier3D(t *testing.T) {
	e := NewEmitter3D(Emitter3DConfig{
		Gravity:      math3d.Vec3{X: 1, Y: -2, Z: 0},
		GravityScale: 0.5,
		LifetimeMin:  2 * time.Second,
		LifetimeMax:  2 * time.Second,
		Seed:         11,
	})
	e.SetWorldGravity(math3d.Vec3{X: 0, Y: -20, Z: 4})
	e.Burst(1)
	e.Step(time.Second / 10)
	if e.Count() != 1 {
		t.Fatalf("got %d particles, want 1", e.Count())
	}
	p := e.Particle(0)
	want := math3d.Vec3{X: 0.1, Y: -1.2, Z: 0.2}
	if p.Velocity.Sub(want).Len() > 1e-4 {
		t.Fatalf("vel = %v, want %v", p.Velocity, want)
	}

	// GravityScaleCurve scales world gravity over lifetime (1 -> 0).
	ec := NewEmitter3D(Emitter3DConfig{
		GravityScale: 1,
		GravityScaleCurve: FloatCurve{
			{T: 0, Value: 1},
			{T: 1, Value: 0},
		},
		LifetimeMin: time.Second,
		LifetimeMax: time.Second,
		Seed:        11,
	})
	ec.SetWorldGravity(math3d.Vec3{Y: -10})
	ec.Burst(1)
	ec.Step(100 * time.Millisecond)
	pEarly := ec.Particle(0)
	dvEarly := pEarly.Velocity.Y
	for range 8 {
		ec.Step(100 * time.Millisecond)
	}
	pBeforeEnd := ec.Particle(0)
	vyBefore := pBeforeEnd.Velocity.Y
	ec.Step(50 * time.Millisecond)
	pLate := ec.Particle(0)
	dvLate := (pLate.Velocity.Y - vyBefore) * 2 // normalize to 100ms
	if !(dvEarly < dvLate && dvLate < 0) {
		t.Fatalf("expected gravity to weaken over lifetime: dvEarly=%v dvLate=%v", dvEarly, dvLate)
	}
}

func TestVelocityOverLifetime2DAnalytic(t *testing.T) {
	const v = float32(40)
	const steps = 60
	const dt = time.Second / 60

	for _, tc := range []struct {
		name     string
		emSpace  SimulationSpace
		volSpace SimulationSpace
		emRot    float32
		wantDX   float32
		wantDY   float32
	}{
		{"world_in_world", SpaceWorld, SpaceWorld, 0, v, 0},
		{"local_in_world_unrotated", SpaceWorld, SpaceLocal, 0, v, 0},
		{"local_in_world_rotated90", SpaceWorld, SpaceLocal, math.Pi / 2, 0, v},
		{"local_in_local_rotated90", SpaceLocal, SpaceLocal, math.Pi / 2, v, 0},
		{"world_in_local_rotated90", SpaceLocal, SpaceWorld, math.Pi / 2, 0, -v},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &Emitter{
				Space:       tc.emSpace,
				Rotation:    tc.emRot,
				LifetimeMin: 2 * time.Second,
				LifetimeMax: 2 * time.Second,
				VelocityOverLifetime: VelocityOverLifetime2D{
					X:     FloatCurve{{T: 0, Value: v}, {T: 1, Value: v}},
					Space: tc.volSpace,
				},
				Seed: 3,
			}
			e.Burst(1)
			for range steps {
				e.Update(dt)
			}
			p := e.Particles()[0]
			if math.Abs(float64(p.X-tc.wantDX)) > 1e-2 || math.Abs(float64(p.Y-tc.wantDY)) > 1e-2 {
				t.Fatalf("pos = (%v, %v), want (%v, %v)", p.X, p.Y, tc.wantDX, tc.wantDY)
			}
		})
	}
}

func TestVelocityOverLifetime3DAnalytic(t *testing.T) {
	const v = float32(15)
	const steps = 60
	const dt = time.Second / 60
	rotY90 := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2)

	for _, tc := range []struct {
		name     string
		emSpace  SimulationSpace
		volSpace SimulationSpace
		emRot    math3d.Quat
		wantPos  math3d.Vec3
	}{
		{"world_in_world", SpaceWorld, SpaceWorld, math3d.QuatIdentity(), math3d.Vec3{X: v}},
		{"local_in_world_rotY90", SpaceWorld, SpaceLocal, rotY90, math3d.Vec3{Z: -v}},
		{"local_in_local_rotY90", SpaceLocal, SpaceLocal, rotY90, math3d.Vec3{X: v}},
		{"world_in_local_rotY90", SpaceLocal, SpaceWorld, rotY90, math3d.Vec3{Z: v}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEmitter3D(Emitter3DConfig{
				Space:       tc.emSpace,
				Rotation:    tc.emRot,
				LifetimeMin: 2 * time.Second,
				LifetimeMax: 2 * time.Second,
				VelocityOverLifetime: VelocityOverLifetime3D{
					X:     FloatCurve{{T: 0, Value: v}, {T: 1, Value: v}},
					Space: tc.volSpace,
				},
				Seed: 5,
			})
			e.Burst(1)
			for range steps {
				e.Step(dt)
			}
			if e.Count() != 1 {
				t.Fatal("expected live particle")
			}
			p := e.Particle(0)
			if p.Position.Sub(tc.wantPos).Len() > 1e-2 {
				t.Fatalf("pos = %v, want %v", p.Position, tc.wantPos)
			}
		})
	}
}

func TestDampingCurveAndOrbitVelocity2D(t *testing.T) {
	// Damping curve from 1 to 0 stops damping at the end of life.
	e := &Emitter{
		SpeedMin:     100,
		SpeedMax:     100,
		DampingMin:   80,
		DampingMax:   80,
		DampingCurve: FloatCurve{{T: 0, Value: 1}, {T: 0.5, Value: 0}, {T: 1, Value: 0}},
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		Seed:         1,
	}
	e.Burst(1)
	for range 6 {
		e.Update(100 * time.Millisecond)
	}
	vMid := e.Particles()[0].VX
	if !(vMid < 100 && vMid > 0) {
		t.Fatalf("expected partial damping by mid-life, got VX=%v", vMid)
	}
	e.Update(200 * time.Millisecond)
	vLate := e.Particles()[0].VX
	if math.Abs(float64(vLate-vMid)) > 1e-4 {
		t.Fatalf("expected damping to stop in second half of life: mid=%v late=%v", vMid, vLate)
	}

	// Orbit velocity of 0.25 turns/s moves a particle a quarter turn clockwise around origin in 1 second.
	eo := &Emitter{
		OrbitVelocityMin: 0.25,
		OrbitVelocityMax: 0.25,
		LifetimeMin:      2 * time.Second,
		LifetimeMax:      2 * time.Second,
		Seed:             2,
	}
	eo.Emit(1, EmitParams{HasPosition: true, X: 100, Y: 0})
	for range 60 {
		eo.Update(time.Second / 60)
	}
	p := eo.Particles()[0]
	if math.Abs(float64(p.X-0)) > 1e-2 || math.Abs(float64(p.Y-100)) > 1e-2 {
		t.Fatalf("after 1s at 0.25 turns/s from (100,0): got (%v, %v), want (0, 100)", p.X, p.Y)
	}
}

func TestLimitVelocity2DAnd3D(t *testing.T) {
	// 2D hard clamp (dampen=1) and half-excess (dampen=0.5).
	eHard := &Emitter{
		SpeedMin:      50,
		SpeedMax:      50,
		LifetimeMin:   2 * time.Second,
		LifetimeMax:   2 * time.Second,
		LimitVelocity: LimitVelocity{Speed: FloatCurve{{T: 0, Value: 20}}, Dampen: 1},
	}
	eHard.Burst(1)
	eHard.Update(time.Second / 60)
	if spd := float32(math.Hypot(float64(eHard.Particles()[0].VX), float64(eHard.Particles()[0].VY))); spd > 20.001 {
		t.Fatalf("2D dampen=1 speed = %v, want <= 20", spd)
	}

	eHalf := &Emitter{
		SpeedMin:      50,
		SpeedMax:      50,
		LifetimeMin:   2 * time.Second,
		LifetimeMax:   2 * time.Second,
		LimitVelocity: LimitVelocity{Speed: FloatCurve{{T: 0, Value: 20}}, Dampen: 0.5},
	}
	eHalf.Burst(1)
	eHalf.Update(time.Second / 60)
	// Excess was 30; after 1 step excess halves to 15 => speed = 35.
	if spd := float32(math.Hypot(float64(eHalf.Particles()[0].VX), float64(eHalf.Particles()[0].VY))); math.Abs(float64(spd-35)) > 1e-3 {
		t.Fatalf("2D dampen=0.5 after 1 step speed = %v, want 35", spd)
	}
	eHalf.Update(time.Second / 60)
	// Excess halves again to 7.5 => speed = 27.5.
	if spd := float32(math.Hypot(float64(eHalf.Particles()[0].VX), float64(eHalf.Particles()[0].VY))); math.Abs(float64(spd-27.5)) > 1e-3 {
		t.Fatalf("2D dampen=0.5 after 2 steps speed = %v, want 27.5", spd)
	}

	// 3D hard clamp and half-excess.
	e3Hard := NewEmitter3D(Emitter3DConfig{
		SpeedMin:      50,
		SpeedMax:      50,
		LifetimeMin:   2 * time.Second,
		LifetimeMax:   2 * time.Second,
		LimitVelocity: LimitVelocity{Speed: FloatCurve{{T: 0, Value: 20}}, Dampen: 1},
	})
	e3Hard.Burst(1)
	e3Hard.Step(time.Second / 60)
	p3 := e3Hard.Particle(0)
	if spd := p3.Velocity.Len(); spd > 20.001 {
		t.Fatalf("3D dampen=1 speed = %v, want <= 20", spd)
	}

	e3Half := NewEmitter3D(Emitter3DConfig{
		SpeedMin:      50,
		SpeedMax:      50,
		LifetimeMin:   2 * time.Second,
		LifetimeMax:   2 * time.Second,
		LimitVelocity: LimitVelocity{Speed: FloatCurve{{T: 0, Value: 20}}, Dampen: 0.5},
	})
	e3Half.Burst(1)
	e3Half.Step(time.Second / 60)
	p3h := e3Half.Particle(0)
	if spd := p3h.Velocity.Len(); math.Abs(float64(spd-35)) > 1e-3 {
		t.Fatalf("3D dampen=0.5 after 1 step speed = %v, want 35", spd)
	}
}

func TestDragQuadratic2DAnd3D(t *testing.T) {
	const k = float32(0.05)
	const vFast = float32(40)
	const vSlow = float32(10)
	const steps = 60
	const dt = time.Second / 60
	const totalT = float32(1.0)

	wantFast := vFast / (1 + k*vFast*totalT)
	wantSlow := vSlow / (1 + k*vSlow*totalT)

	// 2D
	e2 := &Emitter{
		DragQuadratic: k,
		LifetimeMin:   2 * time.Second,
		LifetimeMax:   2 * time.Second,
	}
	e2.Emit(1, EmitParams{HasVelocity: true, VX: vFast})
	e2.Emit(1, EmitParams{HasVelocity: true, VX: vSlow})
	for range steps {
		e2.Update(dt)
	}
	ps := e2.Particles()
	if math.Abs(float64(ps[0].VX-wantFast)) > 1e-2 {
		t.Fatalf("2D fast v=%v, want %v", ps[0].VX, wantFast)
	}
	if math.Abs(float64(ps[1].VX-wantSlow)) > 1e-2 {
		t.Fatalf("2D slow v=%v, want %v", ps[1].VX, wantSlow)
	}
	if (vFast - ps[0].VX) <= (vSlow - ps[1].VX) {
		t.Fatalf("expected fast particle to lose more speed than slow particle")
	}

	// 3D
	e3 := NewEmitter3D(Emitter3DConfig{
		DragQuadratic: k,
		LifetimeMin:   2 * time.Second,
		LifetimeMax:   2 * time.Second,
	})
	e3.Emit(1, EmitParams3D{HasVelocity: true, Velocity: math3d.Vec3{X: vFast}})
	e3.Emit(1, EmitParams3D{HasVelocity: true, Velocity: math3d.Vec3{X: vSlow}})
	for range steps {
		e3.Step(dt)
	}
	p0 := e3.Particle(0)
	p1 := e3.Particle(1)
	if math.Abs(float64(p0.Velocity.X-wantFast)) > 1e-2 {
		t.Fatalf("3D fast v=%v, want %v", p0.Velocity.X, wantFast)
	}
	if math.Abs(float64(p1.Velocity.X-wantSlow)) > 1e-2 {
		t.Fatalf("3D slow v=%v, want %v", p1.Velocity.X, wantSlow)
	}

	// DragMultipliedBySize: larger particle slows down more than smaller particle.
	e3s := NewEmitter3D(Emitter3DConfig{
		DragQuadratic:        k,
		DragMultipliedBySize: true,
		LifetimeMin:          2 * time.Second,
		LifetimeMax:          2 * time.Second,
	})
	e3s.Emit(1, EmitParams3D{HasVelocity: true, Velocity: math3d.Vec3{X: 20}, Size: 1})
	e3s.Emit(1, EmitParams3D{HasVelocity: true, Velocity: math3d.Vec3{X: 20}, Size: 3})
	e3s.Step(time.Second / 2)
	ps0 := e3s.Particle(0)
	ps1 := e3s.Particle(1)
	if !(ps1.Velocity.X < ps0.Velocity.X) {
		t.Fatalf("DragMultipliedBySize: larger particle (%v) should slow more than smaller (%v)", ps1.Velocity.X, ps0.Velocity.X)
	}
}

func TestTurbulenceOctavesAndScroll2DAnd3D(t *testing.T) {
	// 1. Octaves=1 and no scroll is bit-identical to default (Octaves=0).
	t2Base := Turbulence2D{Strength: 25, Scale: 0.3, Speed: 1.2, Seed: 42}
	t2Oct1 := Turbulence2D{Strength: 25, Scale: 0.3, Speed: 1.2, Seed: 42, Octaves: 1}
	for i := range 16 {
		x, y, tm := float32(i)*1.37-4.2, float32(i)*-0.91+2.5, float32(i)*0.15
		ax0, ay0 := t2Base.accel(x, y, tm, 99)
		ax1, ay1 := t2Oct1.accel(x, y, tm, 99)
		if math.Float32bits(ax0) != math.Float32bits(ax1) || math.Float32bits(ay0) != math.Float32bits(ay1) {
			t.Fatalf("2D octaves=1 not bit-identical to default at i=%d: (%v,%v) vs (%v,%v)", i, ax0, ay0, ax1, ay1)
		}
	}

	t3Base := Turbulence3D{Strength: 12, Scale: 0.5, Speed: 0.8, Seed: 42}
	t3Oct1 := Turbulence3D{Strength: 12, Scale: 0.5, Speed: 0.8, Seed: 42, Octaves: 1}
	for i := range 16 {
		p := math3d.Vec3{X: float32(i)*1.1 - 3, Y: float32(i)*0.7 + 1, Z: float32(i) * -0.5}
		tm := float32(i) * 0.2
		a0 := t3Base.accel(p, tm, 99)
		a1 := t3Oct1.accel(p, tm, 99)
		if math.Float32bits(a0.X) != math.Float32bits(a1.X) ||
			math.Float32bits(a0.Y) != math.Float32bits(a1.Y) ||
			math.Float32bits(a0.Z) != math.Float32bits(a1.Z) {
			t.Fatalf("3D octaves=1 not bit-identical to default at i=%d: %v vs %v", i, a0, a1)
		}
	}

	// 2. Scroll {x: 1} at time t equals static field shifted by t along x.
	t2Static := Turbulence2D{Strength: 10, Scale: 0.4, Seed: 7}
	t2Scroll := Turbulence2D{Strength: 10, Scale: 0.4, Seed: 7, Scroll: math2d.Vec2{X: 1}}
	for _, tm := range []float32{0, 0.5, 1.75, 3.2} {
		sx, sy := t2Static.accel(2.0+tm, -1.5, 0, 13)
		gx, gy := t2Scroll.accel(2.0, -1.5, tm, 13)
		if math.Abs(float64(sx-gx)) > 1e-5 || math.Abs(float64(sy-gy)) > 1e-5 {
			t.Fatalf("2D scroll t=%v: got (%v,%v), want (%v,%v)", tm, gx, gy, sx, sy)
		}
	}

	t3Static := Turbulence3D{Strength: 10, Scale: 0.4, Seed: 7}
	t3Scroll := Turbulence3D{Strength: 10, Scale: 0.4, Seed: 7, Scroll: math3d.Vec3{X: 1}}
	for _, tm := range []float32{0, 0.5, 1.75, 3.2} {
		want := t3Static.accel(math3d.Vec3{X: 2.0 + tm, Y: -1.5, Z: 0.8}, 0, 13)
		got := t3Scroll.accel(math3d.Vec3{X: 2.0, Y: -1.5, Z: 0.8}, tm, 13)
		if got.Sub(want).Len() > 1e-5 {
			t.Fatalf("3D scroll t=%v: got %v, want %v", tm, got, want)
		}
	}

	// 3. Adding octaves increases high-frequency spatial energy and is deterministic per seed.
	hfEnergy2D := func(tb Turbulence2D) float64 {
		var sum float64
		const eps = float32(0.05)
		for i := range 40 {
			x := float32(i) * 0.23
			y := float32(i)*0.17 - 1.5
			ax0, ay0 := tb.accel(x, y, 0, 55)
			ax1, ay1 := tb.accel(x+eps, y, 0, 55)
			dx, dy := float64(ax1-ax0), float64(ay1-ay0)
			sum += dx*dx + dy*dy
		}
		return sum
	}
	e2o1 := hfEnergy2D(Turbulence2D{Strength: 10, Scale: 0.5, Seed: 5, Octaves: 1})
	e2o4 := hfEnergy2D(Turbulence2D{Strength: 10, Scale: 0.5, Seed: 5, Octaves: 4})
	if !(e2o4 > e2o1*1.5) {
		t.Fatalf("2D high-frequency energy did not increase with octaves: oct1=%v oct4=%v", e2o1, e2o4)
	}

	hfEnergy3D := func(tb Turbulence3D) float64 {
		var sum float64
		const eps = float32(0.05)
		for i := range 40 {
			p := math3d.Vec3{X: float32(i) * 0.23, Y: float32(i)*0.17 - 1.5, Z: float32(i) * 0.11}
			a0 := tb.accel(p, 0, 55)
			a1 := tb.accel(p.Add(math3d.Vec3{X: eps}), 0, 55)
			d := a1.Sub(a0)
			sum += float64(d.LenSq())
		}
		return sum
	}
	e3o1 := hfEnergy3D(Turbulence3D{Strength: 10, Scale: 0.5, Seed: 5, Octaves: 1})
	e3o4 := hfEnergy3D(Turbulence3D{Strength: 10, Scale: 0.5, Seed: 5, Octaves: 4})
	if !(e3o4 > e3o1*1.5) {
		t.Fatalf("3D high-frequency energy did not increase with octaves: oct1=%v oct4=%v", e3o1, e3o4)
	}
}

func TestGPUUnsupportedFields3DNewForces(t *testing.T) {
	cases := []struct {
		name string
		cfg  Emitter3DConfig
		want string
	}{
		{"gravityScale", Emitter3DConfig{GravityScale: 0.5}, "gravityScale"},
		{"gravityScaleCurve", Emitter3DConfig{GravityScaleCurve: FloatCurve{{T: 0, Value: 1}}}, "gravityScaleCurve"},
		{"velocityOverLifetime", Emitter3DConfig{VelocityOverLifetime: VelocityOverLifetime3D{X: FloatCurve{{T: 0, Value: 5}}}}, "velocityOverLifetime"},
		{"speedModifier", Emitter3DConfig{SpeedModifier: FloatCurve{{T: 0, Value: 2}}}, "speedModifier"},
		{"limitVelocity", Emitter3DConfig{LimitVelocity: LimitVelocity{Speed: FloatCurve{{T: 0, Value: 10}}, Dampen: 1}}, "limitVelocity"},
		{"dragQuadratic", Emitter3DConfig{DragQuadratic: 0.1}, "dragQuadratic"},
		{"dragMultipliedBySize", Emitter3DConfig{DragMultipliedBySize: true}, "dragMultipliedBySize"},
		{"turbulenceOctaves", Emitter3DConfig{Turbulence: Turbulence3D{Strength: 5, Octaves: 3, Scroll: math3d.Vec3{X: 1}}}, "turbulence"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := gpuUnsupportedField3D(tc.cfg); got != tc.want {
				t.Fatalf("gpuUnsupportedField3D() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEffectBindingGravityScale(t *testing.T) {
	raw := `version: 1
params:
  gscale:
    type: float
    float: 0.5
emitters:
  - config:
      gravityScale:
        param: gscale
      lifetimeMin: "2s"
      lifetimeMax: "2s"
      bursts:
        - time: "0s"
          count: 1
emitters3d:
  - config:
      gravityScale:
        param: gscale
      lifetimeMin: "2s"
      lifetimeMax: "2s"
      bursts:
        - time: "0s"
          count: 1
`
	eff, err := UnmarshalEffectYAML([]byte(raw))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}
	player, err := NewEffectPlayer(&eff, EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}
	player.SetWorldGravity2D(0, 100)
	player.SetWorldGravity3D(math3d.Vec3{Y: -20})
	player.Play(0, 0)
	player.Update(time.Second / 10)
	player.Update(time.Second / 10)

	if len(player.slots) != 1 || len(player.slots[0].emitter.Particles()) == 0 {
		t.Fatal("expected live 2D particle in effect")
	}
	if vy := player.slots[0].emitter.Particles()[0].VY; math.Abs(float64(vy-5.0)) > 1e-3 {
		t.Fatalf("2D effect bound gravityScale VY = %v, want 5.0", vy)
	}
	if len(player.slots3D) != 1 || player.slots3D[0].emitter.Count() == 0 {
		t.Fatal("expected live 3D particle in effect")
	}
	p3 := player.slots3D[0].emitter.Particle(0)
	if math.Abs(float64(p3.Velocity.Y-(-1.0))) > 1e-3 {
		t.Fatalf("3D effect bound gravityScale VY = %v, want -1.0", p3.Velocity.Y)
	}
}

func TestForceFieldsRoundTrip2DAnd3D(t *testing.T) {
	cfg2 := Config{
		GravityScale:         0.5,
		DampingMin:           10,
		DampingMax:           20,
		DampingCurve:         FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 0}},
		RadialAccelMin:       5,
		RadialAccelMax:       15,
		RadialAccelCurve:     FloatCurve{{T: 0, Value: 0.5}, {T: 1, Value: 1}},
		TangentialAccelMin:   -5,
		TangentialAccelMax:   5,
		TangentialAccelCurve: FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 0.2}},
		OrbitVelocityMin:     0.25,
		OrbitVelocityMax:     0.5,
		OrbitVelocityCurve:   FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 0}},
		VelocityOverLifetime: VelocityOverLifetime2D{
			X:     FloatCurve{{T: 0, Value: 10}, {T: 1, Value: 20}},
			Y:     FloatCurve{{T: 0, Value: -5}, {T: 1, Value: 5}},
			Space: SpaceLocal,
		},
		SpeedCurve:           FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 0.5}},
		LimitVelocity:        LimitVelocity{Speed: FloatCurve{{T: 0, Value: 20}}, Dampen: 0.5},
		DragQuadratic:        0.02,
		DragMultipliedBySize: true,
		Turbulence: Turbulence2D{
			Strength:         15,
			Scale:            0.25,
			Speed:            0.5,
			Seed:             77,
			Octaves:          4,
			OctaveScale:      2.5,
			OctaveMultiplier: 0.4,
			Scroll:           math2d.Vec2{X: 1, Y: -2},
		},
	}

	y2, err := MarshalConfigYAML(cfg2)
	if err != nil {
		t.Fatalf("MarshalConfigYAML: %v", err)
	}
	got2, err := UnmarshalConfigYAML(y2)
	if err != nil {
		t.Fatalf("UnmarshalConfigYAML: %v", err)
	}
	if !reflect.DeepEqual(got2, cfg2) {
		t.Fatalf("2D YAML round-trip mismatch:\ngot:  %+v\nwant: %+v", got2, cfg2)
	}
	j2, err := MarshalConfigJSON(cfg2)
	if err != nil {
		t.Fatalf("MarshalConfigJSON: %v", err)
	}
	got2j, err := UnmarshalConfigJSON(j2)
	if err != nil {
		t.Fatalf("UnmarshalConfigJSON: %v", err)
	}
	if !reflect.DeepEqual(got2j, cfg2) {
		t.Fatalf("2D JSON round-trip mismatch:\ngot:  %+v\nwant: %+v", got2j, cfg2)
	}

	cfg3 := Emitter3DConfig{
		Drag:                 0.5,
		DragQuadratic:        0.03,
		DragMultipliedBySize: true,
		Gravity:              math3d.Vec3{Y: -1},
		GravityScale:         0.5,
		GravityScaleCurve:    FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 0.5}},
		VelocityOverLifetime: VelocityOverLifetime3D{
			X:     FloatCurve{{T: 0, Value: 4}},
			Y:     FloatCurve{{T: 0, Value: 2}},
			Z:     FloatCurve{{T: 0, Value: -1}},
			Space: SpaceLocal,
		},
		SpeedModifier: FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 2}},
		LimitVelocity: LimitVelocity{Speed: FloatCurve{{T: 0, Value: 20}}, Dampen: 0.75},
		Turbulence: Turbulence3D{
			Strength:         8,
			Scale:            0.5,
			Speed:            0.2,
			Seed:             123,
			Octaves:          3,
			OctaveScale:      2.2,
			OctaveMultiplier: 0.6,
			Scroll:           math3d.Vec3{X: 1, Y: 0, Z: -0.5},
		},
	}

	y3, err := MarshalConfig3DYAML(cfg3)
	if err != nil {
		t.Fatalf("MarshalConfig3DYAML: %v", err)
	}
	got3, err := UnmarshalConfig3DYAML(y3)
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAML: %v", err)
	}
	if !reflect.DeepEqual(got3, cfg3) {
		t.Fatalf("3D YAML round-trip mismatch:\ngot:  %+v\nwant: %+v", got3, cfg3)
	}
	j3, err := MarshalConfig3DJSON(cfg3)
	if err != nil {
		t.Fatalf("MarshalConfig3DJSON: %v", err)
	}
	got3j, err := UnmarshalConfig3DJSON(j3)
	if err != nil {
		t.Fatalf("UnmarshalConfig3DJSON: %v", err)
	}
	if !reflect.DeepEqual(got3j, cfg3) {
		t.Fatalf("3D JSON round-trip mismatch:\ngot:  %+v\nwant: %+v", got3j, cfg3)
	}

	// Validation rejections.
	for _, bad := range []string{
		"version: 1\nunknownForceField: 1\n",
		"version: 1\ndragQuadratic: -0.1\n",
		"version: 1\nlimitVelocity:\n  dampen: 1.5\n",
		"version: 1\nturbulence:\n  strength: 10\n  octaves: 9\n",
		"version: 1\nvelocityOverLifetime:\n  space: invalid\n",
	} {
		if _, err := UnmarshalConfigYAML([]byte(bad)); err == nil {
			t.Errorf("2D UnmarshalConfigYAML accepted invalid input:\n%s", bad)
		}
		if _, err := UnmarshalConfig3DYAML([]byte(bad)); err == nil {
			t.Errorf("3D UnmarshalConfig3DYAML accepted invalid input:\n%s", bad)
		}
	}

	// Zero-value new fields do not appear in marshaled output.
	minimal, err := MarshalConfigYAML(Config{Rate: 10})
	if err != nil {
		t.Fatalf("MarshalConfigYAML minimal: %v", err)
	}
	for _, key := range []string{"gravityScale", "dampingCurve", "orbitVelocity", "velocityOverLifetime", "limitVelocity", "dragQuadratic", "octaves", "scroll"} {
		if strings.Contains(string(minimal), key) {
			t.Errorf("minimal YAML unexpectedly contains %q:\n%s", key, minimal)
		}
	}
}
