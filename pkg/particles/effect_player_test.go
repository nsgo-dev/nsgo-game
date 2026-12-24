package particles_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

const boundEffect = `version: 1
emitters:
  - config:
      space: world
      shape:
        kind: circle
        radius: {param: radius}
      rate: {param: rate, scale: 0.5}
      maxParticles: {param: cap}
      speedMin: {param: speed}
      speedMax: {param: speed}
      colorCurve:
        - t: 0
          color: {param: tint}
    offsetX: {param: origin, scale: 2}
    duration: 1s
params:
  cap:
    type: int
    int: 8
  origin:
    type: float
    float: 2
  radius:
    type: float
    float: 3
  rate:
    type: float
    float: 20
  speed:
    type: float
    float: 4
  tint:
    type: color
    color: "#ff0000ff"
`

func TestEffectBindingsRoundTripIsByteForByte(t *testing.T) {
	e, err := particles.UnmarshalEffectYAML([]byte(boundEffect))
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Emitters) != 1 || len(e.Emitters[0].Bindings) != 7 {
		t.Fatalf("emitters = %d, bindings = %+v", len(e.Emitters), e.Emitters[0].Bindings)
	}
	wantBindings := []particles.EffectBinding{
		{Field: "shape.radius", Param: "radius", Scale: 1, Kind: particles.EffectParamFloat},
		{Field: "rate", Param: "rate", Scale: 0.5, Kind: particles.EffectParamFloat},
		{Field: "maxParticles", Param: "cap", Scale: 1, Kind: particles.EffectParamInt},
		{Field: "speedMin", Param: "speed", Scale: 1, Kind: particles.EffectParamFloat},
		{Field: "speedMax", Param: "speed", Scale: 1, Kind: particles.EffectParamFloat},
		{Field: "colorCurve[0].color", Param: "tint", Scale: 1, Kind: particles.EffectParamColor},
		{Field: "offsetX", Param: "origin", Scale: 2, Kind: particles.EffectParamFloat},
	}
	got := e.Emitters[0].Bindings
	if len(got) != len(wantBindings) {
		t.Fatalf("bindings = %+v, want %+v", got, wantBindings)
	}
	for i := range wantBindings {
		if got[i] != wantBindings[i] {
			t.Errorf("binding %d = %+v, want %+v", i, got[i], wantBindings[i])
		}
	}
	cfg := e.Emitters[0].Config
	if cfg == nil || cfg.Rate != 20 || cfg.SpeedMin != 4 || cfg.Shape.Radius() != 3 || cfg.MaxParticles != 8 || cfg.ColorCurve[0].Color != core.Color(0xff0000ff) {
		t.Fatalf("parsed config = %+v", cfg)
	}
	out, err := particles.MarshalEffectYAML(e)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != boundEffect {
		t.Fatalf("round trip changed the file:\n%s", out)
	}
}

func TestEffectBindingRefusesBadBindings(t *testing.T) {
	for name, tc := range map[string]struct {
		data  string
		field string
	}{
		"unknown param": {
			data:  "version: 1\nemitters:\n  - config:\n      rate: {param: missing}\n",
			field: "emitters[0].config.rate",
		},
		"wrong type": {
			data:  "version: 1\nemitters:\n  - config:\n      rate: {param: n}\nparams:\n  n: {type: int, int: 1}\n",
			field: "emitters[0].config.rate",
		},
		"color needs color": {
			data:  "version: 1\nemitters:\n  - config:\n      colorCurve:\n        - t: 0\n          color: {param: f}\nparams:\n  f: {type: float, float: 1}\n",
			field: "emitters[0].config.colorCurve[0].color",
		},
		"color scale": {
			data:  "version: 1\nemitters:\n  - config:\n      colorCurve:\n        - t: 0\n          color: {param: c, scale: 2}\nparams:\n  c: {type: color, color: \"#ffffff\"}\n",
			field: "",
		},
		"not a field": {
			data:  "version: 1\nemitters:\n  - config:\n      frameNames: {param: f}\nparams:\n  f: {type: float, float: 1}\n",
			field: "",
		},
		"duration field": {
			data:  "version: 1\nemitters:\n  - config:\n      lifetimeMin: {param: f}\nparams:\n  f: {type: float, float: 1}\n",
			field: "",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := particles.UnmarshalEffectYAML([]byte(tc.data))
			if err == nil {
				t.Fatal("loaded an invalid binding")
			}
			if tc.field == "" {
				return
			}
			le, ok := loaderr.As(err)
			if !ok || le.Field != tc.field {
				t.Fatalf("error %v at field %q, want field %q", err, fieldOf(le), tc.field)
			}
		})
	}
}

func TestEffectBindingSetParamAppliesOnNextStep(t *testing.T) {
	e, err := particles.UnmarshalEffectYAML([]byte(boundEffect))
	if err != nil {
		t.Fatal(err)
	}
	p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
	if err != nil {
		t.Fatal(err)
	}
	p.Play(100, 50)
	em := p.Emitters()[0]
	if em.Rate != 10 || em.SpeedMin != 4 || em.SpeedMax != 4 || em.Shape.Radius() != 3 || em.MaxParticles != 8 {
		t.Fatalf("initial emitter = rate %v speed %v/%v radius %v max %d", em.Rate, em.SpeedMin, em.SpeedMax, em.Shape.Radius(), em.MaxParticles)
	}
	if em.X != 104 {
		t.Fatalf("x = %v, want 104 (100 + offset 2 * scale 2)", em.X)
	}
	for name, value := range map[string]any{"rate": 40.0, "speed": 8.0, "radius": 6.0, "cap": 16, "tint": core.Color(0x00ff00ff), "origin": 3.0} {
		if err := e.SetParam(name, value); err != nil {
			t.Fatalf("SetParam(%s, %v): %v", name, value, err)
		}
	}
	p.Update(time.Second / 60)
	if em.Rate != 20 || em.SpeedMin != 8 || em.SpeedMax != 8 || em.Shape.Radius() != 6 || em.MaxParticles != 16 {
		t.Fatalf("emitter after SetParam = rate %v speed %v/%v radius %v max %d", em.Rate, em.SpeedMin, em.SpeedMax, em.Shape.Radius(), em.MaxParticles)
	}
	if em.X != 106 {
		t.Fatalf("x = %v, want 106 after the origin param changed", em.X)
	}
	if got := p.Emitters()[0].Config().ColorCurve[0].Color; got != core.Color(0x00ff00ff) {
		t.Fatalf("curve color = %#x, want #00ff00ff", got)
	}
	p.SetTransform(10, 10, 0)
	if em.X != 16 || em.Y != 10 {
		t.Fatalf("emitter at (%v, %v), want (16, 10)", em.X, em.Y)
	}
	if err := p.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestEffectPlayerHonoursDelayDurationAndQuality(t *testing.T) {
	const data = `version: 1
emitters:
  - config:
      rate: 100
      lifetimeMin: 50ms
      lifetimeMax: 50ms
    delay: 100ms
    duration: 200ms
  - config:
      rate: 50
      lifetimeMin: 20ms
      lifetimeMax: 20ms
    minQuality: medium
`
	e, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
	if err != nil {
		t.Fatal(err)
	}
	p.Play(0, 0)
	first, second := p.Emitters()[0], p.Emitters()[1]
	for i := 0; i < 10; i++ {
		p.Update(10 * time.Millisecond)
	}
	if first.Count() != 0 || p.Elapsed() != 100*time.Millisecond {
		t.Fatalf("before delay: count %d elapsed %v", first.Count(), p.Elapsed())
	}
	p.Update(10 * time.Millisecond)
	if first.Count() == 0 {
		t.Fatal("no particles in the emitter's first step after its delay")
	}
	// The third emitter's particles live 20ms; before the fifth 10ms step its rate has emitted some.
	for i := 0; i < 5; i++ {
		p.Update(10 * time.Millisecond)
	}
	if second.Count() == 0 {
		t.Fatal("the medium minQuality emitter never played at High")
	}
	p.SetQuality(quality.Low)
	before := second.Count()
	for i := 0; i < 10; i++ {
		p.Update(10 * time.Millisecond)
	}
	if second.Count() != before {
		t.Fatalf("low quality changed the medium emitter's particles: %d -> %d", before, second.Count())
	}
	// The first emitter's window ends at 300ms; by 410ms its 50ms particles have aged out.
	for i := 0; i < 15; i++ {
		p.Update(10 * time.Millisecond)
	}
	if p.Elapsed() < 400*time.Millisecond {
		t.Fatalf("elapsed = %v, want at least 400ms", p.Elapsed())
	}
	if first.Count() != 0 {
		t.Fatalf("particles alive after the emitter's duration: %d", first.Count())
	}
	if first.Rate != 100 {
		t.Fatalf("rate = %v, want the configured 100", first.Rate)
	}
}

func TestEffectPlayerFromFileBackedEmitters(t *testing.T) {
	sparks := particles.Config{Rate: 100, LifetimeMin: time.Second, LifetimeMax: time.Second}
	e := particles.Effect{Emitters: []particles.EffectEmitter{{File: "fx/sparks.particles.yaml", Delay: 50 * time.Millisecond, OffsetX: 3}}}
	p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{Particle2D: func(path string) (particles.Config, error) {
		if path != "fx/sparks.particles.yaml" {
			t.Errorf("loaded %q", path)
		}
		return sparks, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	p.Play(7, 8)
	em := p.Emitters()[0]
	if em.Rate != 100 || em.X != 10 || em.Y != 8 {
		t.Fatalf("file emitter = rate %v at (%v, %v), want 100 at (10, 8)", em.Rate, em.X, em.Y)
	}
	p.Update(40 * time.Millisecond)
	if em.Count() != 0 {
		t.Fatalf("emitted before the delay: %d", em.Count())
	}
	p.Update(100 * time.Millisecond)
	if em.Count() == 0 {
		t.Fatal("file-backed emitter did not emit after its delay")
	}
	if _, err := particles.NewEffectPlayer(&e, particles.EffectFiles{}); err == nil || !strings.Contains(err.Error(), "no particle 2D loader") {
		t.Fatalf("missing loader error = %v", err)
	}
}

func TestEffectPlayerCullsByViewAndDistance(t *testing.T) {
	const data = `version: 1
emitters:
  - config:
      rate: 100
      lifetimeMin: 1s
      lifetimeMax: 1s
`
	e, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
	if err != nil {
		t.Fatal(err)
	}
	p.Play(500, 500)
	p.SetCull(particles.EffectCull{View: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 100, Height: 100}}})
	if !p.Culled() {
		t.Fatal("off-screen effect was not culled")
	}
	p.Update(time.Second)
	if p.Elapsed() != 0 || p.Emitters()[0].Count() != 0 {
		t.Fatalf("culled effect stepped: elapsed %v count %d", p.Elapsed(), p.Emitters()[0].Count())
	}
	p.Play(50, 50)
	if p.Culled() {
		t.Fatal("on-screen effect was culled")
	}
	p.Update(100 * time.Millisecond)
	if p.Emitters()[0].Count() == 0 {
		t.Fatal("on-screen effect did not emit")
	}
	p.SetCull(particles.EffectCull{Viewer: core.Point{X: 0, Y: 0}, MaxDistance: 10})
	p.Play(0, 1000)
	if !p.Culled() {
		t.Fatal("distant effect was not culled")
	}
	p.Play(5, 0)
	if p.Culled() {
		t.Fatal("near effect was culled by distance")
	}
	p.SetCull(particles.EffectCull{})
	if p.Culled() {
		t.Fatal("effect culled with culling disabled")
	}
}

func TestEffectPlayerReportsDeathAndCollisionEvents(t *testing.T) {
	collider := &particles.TileGridCollider{TileSize: 10, SolidAt: func(col, row int) bool { return row >= 1 }}
	const data = `version: 1
emitters:
  - config:
      x: 5
      y: 5
      rate: 100
      lifetimeMin: 100ms
      lifetimeMax: 100ms
      speedMin: 100
      speedMax: 100
      angleMin: 1.5708
      angleMax: 1.5708
      collision:
        enabled: true
        mode: kill
    events:
      death: true
      collision: true
      maxPerSecond: 1000
`
	e, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
	if err != nil {
		t.Fatal(err)
	}
	em := p.Emitters()[0]
	em.Collision.Collider = collider
	var events []particles.Event
	p.OnEvent(func(ev particles.Event) { events = append(events, ev) })
	p.Play(0, 0)
	for i := 0; i < 10; i++ {
		p.Update(10 * time.Millisecond)
	}
	var deaths, collisions int
	for _, ev := range events {
		switch ev.Kind {
		case particles.EventDeath:
			deaths++
		case particles.EventCollision:
			collisions++
			if !(ev.Y >= 9) || !(ev.Y <= 11) {
				t.Errorf("collision at y=%v, want the y=10 tile edge", ev.Y)
			}
			if !(math.Abs(float64(ev.VY)) >= 99) {
				t.Errorf("collision velocity = (%v, %v), want downward 100", ev.VX, ev.VY)
			}
		}
		if ev.Emitter != 0 {
			t.Errorf("event emitter = %d, want 0", ev.Emitter)
		}
	}
	if collisions == 0 || deaths == 0 {
		t.Fatalf("events = %+v, want deaths and collisions", events)
	}
	// A second player without event opt-in reports nothing.
	const quiet = `version: 1
emitters:
  - config:
      rate: 10
      lifetimeMin: 10ms
      lifetimeMax: 10ms
`
	e2, err := particles.UnmarshalEffectYAML([]byte(quiet))
	if err != nil {
		t.Fatal(err)
	}
	p2, err := particles.NewEffectPlayer(&e2, particles.EffectFiles{})
	if err != nil {
		t.Fatal(err)
	}
	called := false
	p2.OnEvent(func(particles.Event) { called = true })
	p2.Play(0, 0)
	p2.Update(time.Second)
	if called {
		t.Fatal("an emitter without event opt-in reported events")
	}
}

func TestEffectPlayerRateLimitsEvents(t *testing.T) {
	const data = `version: 1
emitters:
  - config:
      rate: 100
      lifetimeMin: 5ms
      lifetimeMax: 5ms
    events:
      death: true
      maxPerSecond: 2
`
	e, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	p.OnEvent(func(particles.Event) { count++ })
	p.Play(0, 0)
	for i := 0; i < 100; i++ {
		p.Update(10 * time.Millisecond)
	}
	if count > 2 {
		t.Fatalf("reported %d death events in one second, want at most 2", count)
	}
	for i := 0; i < 100; i++ {
		p.Update(10 * time.Millisecond)
	}
	if count > 4 {
		t.Fatalf("reported %d death events over two seconds, want at most 4", count)
	}
}

func TestEffectPlayerStopsEmissionAndAgesParticles(t *testing.T) {
	const data = `version: 1
emitters:
  - config:
      rate: 100
      lifetimeMin: 100ms
      lifetimeMax: 100ms
`
	e, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
	if err != nil {
		t.Fatal(err)
	}
	p.Play(0, 0)
	p.Update(100 * time.Millisecond)
	if p.TotalCount() == 0 {
		t.Fatal("no particles before Stop")
	}
	p.Stop()
	before := p.TotalCount()
	p.Update(20 * time.Millisecond)
	if p.TotalCount() > before {
		t.Fatalf("Stop kept emitting: %d -> %d", before, p.TotalCount())
	}
	// Particles age out within their 100ms lifetime after emission stops.
	p.Update(150 * time.Millisecond)
	if p.TotalCount() != 0 {
		t.Fatalf("particles still alive after their lifetime: %d", p.TotalCount())
	}
}

func TestEffectBindingKeepsShapeKind(t *testing.T) {
	for _, tc := range []struct {
		name     string
		data     string
		kind     string
		param    string
		initial  float32
		changed  float64
		readSize func(particles.Shape) float32
	}{
		{
			name: "ring radius",
			data: `version: 1
emitters:
  - config:
      space: world
      shape:
        kind: ring
        radius: {param: radius}
params:
  radius:
    type: float
    float: 4
`,
			kind:     "ring",
			param:    "radius",
			initial:  4,
			changed:  7,
			readSize: func(s particles.Shape) float32 { return s.Radius() },
		},
		{
			name: "rect width",
			data: `version: 1
emitters:
  - config:
      space: world
      shape:
        kind: rect
        width: {param: width}
        height: 3
params:
  width:
    type: float
    float: 2
`,
			kind:     "rect",
			param:    "width",
			initial:  2,
			changed:  5,
			readSize: func(s particles.Shape) float32 { return s.Width() },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, err := particles.UnmarshalEffectYAML([]byte(tc.data))
			if err != nil {
				t.Fatal(err)
			}
			if got := e.Emitters[0].Config.Shape; got.Kind() != tc.kind || tc.readSize(got) != tc.initial {
				t.Fatalf("parsed shape = %s %v, want %s %v", got.Kind(), tc.readSize(got), tc.kind, tc.initial)
			}
			out, err := particles.MarshalEffectYAML(e)
			if err != nil {
				t.Fatal(err)
			}
			if string(out) != tc.data {
				t.Fatalf("round trip changed the shape kind or binding:\n%s", out)
			}
			p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
			if err != nil {
				t.Fatal(err)
			}
			p.Play(0, 0)
			em := p.Emitters()[0]
			if em.Shape.Kind() != tc.kind || tc.readSize(em.Shape) != tc.initial {
				t.Fatalf("player shape = %s %v, want %s %v", em.Shape.Kind(), tc.readSize(em.Shape), tc.kind, tc.initial)
			}
			if err := e.SetParam(tc.param, tc.changed); err != nil {
				t.Fatal(err)
			}
			p.Update(time.Second / 60)
			if em.Shape.Kind() != tc.kind || tc.readSize(em.Shape) != float32(tc.changed) {
				t.Fatalf("shape after SetParam = %s %v, want %s %v", em.Shape.Kind(), tc.readSize(em.Shape), tc.kind, tc.changed)
			}
			if err := p.Err(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEffectBindingRefusesShapeSizeTheKindDoesNotTake(t *testing.T) {
	for name, tc := range map[string]struct {
		data  string
		field string
	}{
		"point radius": {
			data:  "version: 1\nemitters:\n  - config:\n      shape:\n        kind: point\n        radius: {param: r}\nparams:\n  r: {type: float, float: 0}\n",
			field: "emitters[0].shape.radius",
		},
		"circle width": {
			data:  "version: 1\nemitters:\n  - config:\n      shape:\n        kind: circle\n        width: {param: r}\nparams:\n  r: {type: float, float: 0}\n",
			field: "emitters[0].shape.width",
		},
		"rect radius": {
			data:  "version: 1\nemitters:\n  - config:\n      shape:\n        kind: rect\n        radius: {param: r}\nparams:\n  r: {type: float, float: 0}\n",
			field: "emitters[0].shape.radius",
		},
		"sub-emitter ring width": {
			data:  "version: 1\nemitters:\n  - config:\n      subEmitters:\n        - trigger: death\n          config:\n            shape:\n              kind: ring\n              width: {param: r}\nparams:\n  r: {type: float, float: 0}\n",
			field: "emitters[0].subEmitters[0].config.shape.width",
		},
		"3D sphere width": {
			data:  "version: 1\nemitters3d:\n  - config:\n      shape:\n        kind: sphere\n        width: {param: r}\nparams:\n  r: {type: float, float: 0}\n",
			field: "emitters3d[0].shape.width",
		},
		"3D box radius": {
			data:  "version: 1\nemitters3d:\n  - config:\n      shape:\n        kind: box\n        radius: {param: r}\nparams:\n  r: {type: float, float: 0}\n",
			field: "emitters3d[0].shape.radius",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := particles.UnmarshalEffectYAML([]byte(tc.data))
			if err == nil {
				t.Fatal("loaded a shape size its kind does not take")
			}
			le, ok := loaderr.As(err)
			if !ok || le.Field != tc.field {
				t.Fatalf("error %v at field %q, want field %q", err, fieldOf(le), tc.field)
			}
		})
	}
}

func TestEffectPlayerCulls3DOnlyEffect(t *testing.T) {
	const data = `version: 1
emitters3d:
  - config:
      space: world
      rate: 100
      lifetimeMin: 1s
      lifetimeMax: 1s
      speedMin: 0
      speedMax: 0
`
	e, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
	if err != nil {
		t.Fatal(err)
	}
	view := core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 100, Height: 100}}
	p.SetCull(particles.EffectCull{View: view})
	p.Play(50, 50)
	if p.Culled() {
		t.Fatal("a 3D emitter inside the view was culled")
	}
	p.Update(100 * time.Millisecond)
	if p.Emitters3D()[0].Count() == 0 {
		t.Fatal("a visible 3D emitter did not emit")
	}
	p.Play(500, 500)
	if !p.Culled() {
		t.Fatal("a 3D emitter outside the view was not culled")
	}
	p.SetCull(particles.EffectCull{Viewer: core.Point{X: 50, Y: 50}, MaxDistance: 10})
	p.Play(50, 50)
	if p.Culled() {
		t.Fatal("a 3D emitter near the viewer was culled by distance")
	}
	p.Play(500, 500)
	if !p.Culled() {
		t.Fatal("a distant 3D emitter was not culled")
	}
}

func TestEffectFile3DShape(t *testing.T) {
	const data = `version: 1
emitters3d:
  - config:
      space: world
      shape:
        kind: point
      billboard: spherical
      blend: alpha
      rate: {param: rate}
      lifetimeMin: 200ms
      lifetimeMax: 200ms
      speedMin: 2
      speedMax: 2
    offsetX: 1
    offsetY: 2
    offsetZ: 3
    delay: 10ms
    duration: 100ms
    minQuality: low
params:
  rate:
    type: float
    float: 100
`
	e, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Emitters3D) != 1 || e.Emitters3D[0].OffsetZ != 3 || e.Emitters3D[0].Delay != 10*time.Millisecond {
		t.Fatalf("3D emitter = %+v", e.Emitters3D)
	}
	out, err := particles.MarshalEffectYAML(e)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != data {
		t.Fatalf("3D effect round trip changed the file:\n%s", out)
	}
	p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
	if err != nil {
		t.Fatal(err)
	}
	p.Play(10, 20)
	p.Update(100 * time.Millisecond)
	if got := p.Emitters3D()[0].Position; got.X != 11 || got.Y != 22 || got.Z != 3 {
		t.Fatalf("3D emitter position = %+v, want (11, 22, 3)", got)
	}
	if p.Emitters3D()[0].Count() == 0 {
		t.Fatal("3D emitter did not emit after its delay")
	}
	if err := e.SetParam("rate", 200.0); err != nil {
		t.Fatal(err)
	}
	p.Update(time.Millisecond)
	if got := p.Emitters3D()[0].Rate; got != 200 {
		t.Fatalf("3D bound rate after SetParam = %v, want 200", got)
	}
}

func TestEffectPlayerPlayingStateSetZAndAtlasAtomicity(t *testing.T) {
	const data = `version: 1
emitters:
  - config:
      rate: 100
      lifetimeMin: 100ms
      lifetimeMax: 100ms
      z: 3
      frameNames:
        - spark
  - config:
      rate: 100
      lifetimeMin: 100ms
      lifetimeMax: 100ms
      z: 7
      frameNames:
        - smoke
`
	e, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Playing() {
		t.Fatal("Playing() true before Play")
	}
	p.Play(0, 0)
	if !p.Playing() {
		t.Fatal("Playing() false after Play")
	}
	// SetZ and ClearZ apply immediately even after Play.
	p.SetZ(42)
	if p.Emitters()[0].Z != 42 || p.Emitters()[1].Z != 42 {
		t.Fatalf("SetZ did not apply immediately: got %d, %d", p.Emitters()[0].Z, p.Emitters()[1].Z)
	}
	p.ClearZ()
	if p.Emitters()[0].Z != 3 || p.Emitters()[1].Z != 7 {
		t.Fatalf("ClearZ did not restore config Z: got %d, %d", p.Emitters()[0].Z, p.Emitters()[1].Z)
	}
	// SetAtlas fails atomically without mutating slot 0 when slot 1 misses a frame.
	goodAtlas := &sprite.Atlas{Frames: map[string]sprite.Frame{
		"spark": {Name: "spark", W: 4, H: 4},
		"smoke": {Name: "smoke", W: 8, H: 8},
	}}
	if err := p.SetAtlas(goodAtlas); err != nil {
		t.Fatalf("SetAtlas(good): %v", err)
	}
	badAtlas := &sprite.Atlas{Frames: map[string]sprite.Frame{
		"spark": {Name: "spark", W: 16, H: 16},
	}}
	if err := p.SetAtlas(badAtlas); err == nil {
		t.Fatal("SetAtlas(bad) succeeded despite missing smoke frame")
	}
	if p.Emitters()[0].Atlas != goodAtlas || len(p.Emitters()[0].Frames) != 1 || p.Emitters()[0].Frames[0].W != 4 {
		t.Fatalf("failed SetAtlas mutated slot 0: atlas=%v frames=%+v", p.Emitters()[0].Atlas, p.Emitters()[0].Frames)
	}
	if err := p.SetAtlas(nil); err != nil {
		t.Fatalf("SetAtlas(nil): %v", err)
	}
	if p.Emitters()[0].Atlas != nil || len(p.Emitters()[0].Frames) != 0 {
		t.Fatalf("SetAtlas(nil) did not clear frames: %+v", p.Emitters()[0].Frames)
	}
	// Stop marks Playing() false while trailing particles still age out.
	p.Update(50 * time.Millisecond)
	if p.TotalCount() == 0 {
		t.Fatal("expected particles before Stop")
	}
	p.Stop()
	if p.Playing() {
		t.Fatal("Playing() still true after Stop")
	}
	p.Update(150 * time.Millisecond)
	if p.TotalCount() != 0 {
		t.Fatalf("trailing particles did not expire after Stop: %d", p.TotalCount())
	}
}

func TestEffectPlayerReentrantOnEventCallbacks(t *testing.T) {
	const data = `version: 1
emitters:
  - config:
      rate: 200
      lifetimeMin: 10ms
      lifetimeMax: 10ms
    events:
      death: true
`
	e, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
	if err != nil {
		t.Fatal(err)
	}
	// 1) Re-entrant Play() inside OnEvent must not panic or overwrite Elapsed() back to the old step time.
	restarted := false
	p.OnEvent(func(particles.Event) {
		if !restarted {
			restarted = true
			p.Play(10, 20)
		}
	})
	p.Play(0, 0)
	p.Update(20 * time.Millisecond)
	p.Update(20 * time.Millisecond)
	if !restarted {
		t.Fatal("expected death event to trigger re-entrant Play")
	}
	if p.Elapsed() != 0 {
		t.Fatalf("Elapsed() after re-entrant Play = %v, want 0", p.Elapsed())
	}
	// 2) Re-entrant Stop() and OnEvent(nil) inside OnEvent must stop cleanly and suppress further events in the batch.
	calls := 0
	p.OnEvent(func(particles.Event) {
		calls++
		p.Stop()
		p.OnEvent(nil)
	})
	p.Update(20 * time.Millisecond)
	p.Update(20 * time.Millisecond)
	if calls != 1 {
		t.Fatalf("expected exactly 1 callback before OnEvent(nil), got %d", calls)
	}
	if p.Playing() {
		t.Fatal("expected Playing() false after re-entrant Stop()")
	}
}

func TestEffectPlayerEdgeCasesValidationBoundsAndOverflow(t *testing.T) {
	// 1) Path traversal and "." refused directly by NewEffectPlayer without YAML parsing.
	for _, badPath := range []string{"../secret.yaml", ".", "/etc/passwd"} {
		bad := particles.Effect{Emitters: []particles.EffectEmitter{{File: badPath}}}
		if _, err := particles.NewEffectPlayer(&bad, particles.EffectFiles{
			Particle2D: func(string) (particles.Config, error) {
				t.Fatalf("loader must not be called for invalid path %q", badPath)
				return particles.Config{}, nil
			},
		}); err == nil {
			t.Errorf("NewEffectPlayer accepted invalid file path %q", badPath)
		}
	}

	// 2) Ring shape and nested sub-emitter shape bindings preserve shape kind on round-trip and runtime.
	const ringYAML = `version: 1
emitters:
  - config:
      space: world
      shape:
        kind: ring
        radius: {param: r}
      rate: 10
      subEmitters:
        - trigger: death
          burstCount: 2
          config:
            space: world
            shape:
              kind: ring
              radius: {param: r, scale: 0.5}
params:
  r:
    type: float
    float: 8
`
	ringEff, err := particles.UnmarshalEffectYAML([]byte(ringYAML))
	if err != nil {
		t.Fatalf("unmarshal ring effect: %v", err)
	}
	ringOut, err := particles.MarshalEffectYAML(ringEff)
	if err != nil {
		t.Fatalf("marshal ring effect: %v", err)
	}
	if string(ringOut) != ringYAML {
		t.Fatalf("ring effect round trip changed:\n%s", ringOut)
	}
	ringPlayer, err := particles.NewEffectPlayer(&ringEff, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer(ring): %v", err)
	}
	if got := ringPlayer.Emitters()[0].Shape.Kind(); got != "ring" {
		t.Fatalf("ring shape mutated to %q", got)
	}
	if err := ringEff.SetParam("r", -5.0); err != nil {
		t.Fatal(err)
	}
	ringPlayer.Play(0, 0)
	ringPlayer.Update(10 * time.Millisecond)
	if ringPlayer.Emitters()[0].Shape.Kind() != "ring" || ringPlayer.Emitters()[0].Shape.Radius() != 0 {
		t.Fatalf("negative ring radius not clamped or kind lost: kind=%q r=%v", ringPlayer.Emitters()[0].Shape.Kind(), ringPlayer.Emitters()[0].Shape.Radius())
	}
	// Overflowing float32 scale sets Err() instead of injecting +Inf.
	if err := ringEff.SetParam("r", float64(math.MaxFloat32)*2); err != nil {
		t.Fatal(err)
	}
	ringPlayer.Update(10 * time.Millisecond)
	if ringPlayer.Err() == nil {
		t.Fatal("expected Err() on float32 overflow binding")
	}

	// 3) 3D-only effect culls against its actual world position (not (0,0)), and NaN/Inf cull bounds never spuriously cull.
	const only3D = `version: 1
emitters3d:
  - config:
      space: world
      shape:
        kind: point
      billboard: spherical
      blend: alpha
      rate: 10
      rotation:
        w: {param: rw}
params:
  rw:
    type: float
    float: 1
`
	e3d, err := particles.UnmarshalEffectYAML([]byte(only3D))
	if err != nil {
		t.Fatalf("unmarshal 3D rotation.w effect: %v", err)
	}
	out3d, err := particles.MarshalEffectYAML(e3d)
	if err != nil {
		t.Fatalf("marshal 3D rotation.w effect: %v", err)
	}
	if !strings.Contains(string(out3d), "w: {param: rw}") {
		t.Fatalf("3D rotation.w binding lost on marshal:\n%s", out3d)
	}
	p3d, err := particles.NewEffectPlayer(&e3d, particles.EffectFiles{})
	if err != nil {
		t.Fatal(err)
	}
	p3d.Play(500, 500)
	p3d.SetCull(particles.EffectCull{View: core.Bounds{Origin: core.Point{X: 450, Y: 450}, Size: core.Size{Width: 100, Height: 100}}})
	if p3d.Culled() {
		t.Fatal("on-screen 3D-only effect was culled")
	}
	p3d.SetCull(particles.EffectCull{View: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 100, Height: 100}}})
	if !p3d.Culled() {
		t.Fatal("off-screen 3D-only effect was not culled")
	}
	p3d.SetCull(particles.EffectCull{
		View:        core.Bounds{Origin: core.Point{X: core.Points(math.NaN()), Y: 0}, Size: core.Size{Width: 100, Height: 100}},
		MaxDistance: float32(math.NaN()),
	})
	if p3d.Culled() {
		t.Fatal("NaN cull parameters must not cull effect")
	}

	// 4) Offscreen-to-onscreen wake via bound offsetX parameter.
	eWake, err := particles.UnmarshalEffectYAML([]byte(boundEffect))
	if err != nil {
		t.Fatal(err)
	}
	if err := eWake.SetParam("origin", 500.0); err != nil {
		t.Fatal(err)
	}
	pWake, err := particles.NewEffectPlayer(&eWake, particles.EffectFiles{})
	if err != nil {
		t.Fatal(err)
	}
	pWake.Play(0, 0)
	pWake.SetCull(particles.EffectCull{View: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 100, Height: 100}}})
	if !pWake.Culled() {
		t.Fatal("expected effect at offset 1000 to be culled")
	}
	if err := eWake.SetParam("origin", 10.0); err != nil {
		t.Fatal(err)
	}
	pWake.Update(50 * time.Millisecond)
	if pWake.Culled() || pWake.Elapsed() == 0 {
		t.Fatalf("moving bound offset back on-screen did not wake player: culled=%v elapsed=%v", pWake.Culled(), pWake.Elapsed())
	}

	// 5) Retyped param after load reports Err(), and SetParamValue refuses Inf for int params.
	if err := eWake.SetParamValue("cap", math.Inf(1)); err == nil {
		t.Fatal("SetParamValue accepted +Inf for int param")
	}
	eWake.Params["rate"] = particles.EffectParam{Type: particles.EffectParamInt, Int: 5}
	if err := eWake.SetParam("origin", 11.0); err != nil {
		t.Fatal(err)
	}
	pWake.Update(10 * time.Millisecond)
	if pWake.Err() == nil {
		t.Fatal("expected Err() when bound param was retyped after load")
	}

	// 6) Deeply nested subEmitters YAML is refused cleanly without stack overflow.
	var sb strings.Builder
	sb.WriteString("version: 1\nemitters:\n  - config:\n")
	indent := "      "
	for range 32 {
		sb.WriteString(indent + "subEmitters:\n")
		sb.WriteString(indent + "  - trigger: death\n")
		sb.WriteString(indent + "    config:\n")
		indent += "      "
	}
	sb.WriteString(indent + "rate: 1\n")
	if _, err := particles.UnmarshalEffectYAML([]byte(sb.String())); err == nil {
		t.Fatal("expected deeply nested subEmitters effect to be refused")
	}

	// 7) Nil receiver safety.
	var nilPlayer *particles.EffectPlayer
	nilPlayer.Play(0, 0)
	nilPlayer.Stop()
	nilPlayer.SetTransform(1, 2, 3)
	nilPlayer.Update(time.Second)
	nilPlayer.Draw(nil)
	if nilPlayer.Playing() || nilPlayer.Culled() || nilPlayer.TotalCount() != 0 {
		t.Fatal("nil EffectPlayer returned unexpected non-zero state")
	}
}
