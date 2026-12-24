package cuefx_test

import (
	"image"
	"image/color"
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/cues"
	"github.com/nsgo-dev/nsgo-game/pkg/cues/cuefx"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// sprayFS holds continuous emitters at 40 particles per second whose particles outlive every test, so a live count is the number emitted.
func sprayFS() fstest.MapFS {
	return fstest.MapFS{
		"fx/spray.particles.yaml": {Data: []byte(`version: 1
rate: 40
maxParticles: 256
lifetimeMin: 10s
lifetimeMax: 10s
`)},
		"fx/spray.particles3d.yaml": {Data: []byte(`version: 1
rate: 40
maxParticles: 256
lifetimeMin: 10s
lifetimeMax: 10s
`)},
		"fx/spray.effect.yaml": {Data: []byte(`version: 1
emitters:
  - file: fx/spray.particles.yaml
    duration: 250ms
emitters3d:
  - file: fx/spray.particles3d.yaml
    offsetZ: 2
    duration: 250ms
`)},
	}
}

func emittedCounts(r *cuefx.Runner) (d2, d3 int) {
	r.ForEachEmitter(func(e *particles.Emitter) { d2 += e.Count() })
	r.ForEachEmitter3D(func(e *particles.Emitter3D) { d3 += e.TotalCount() })
	return d2, d3
}

// TestOnceCueEmitsRateTimesDuration checks that a once cue whose continuous emitter has a stated duration emits Rate * duration particles spread over that duration, from the cue's particles.duration or else the effect emitter's own duration, and that a step crossing the end of the window emits only its part inside the window.
func TestOnceCueEmitsRateTimesDuration(t *testing.T) {
	set, err := cues.Parse([]byte(`version: 1
cues:
  - tag: cue.spray.cue
    once: true
    particles:
      file: fx/spray.particles.yaml
      duration: 250ms
  - tag: cue.spray.cue3d
    once: true
    particles:
      file: fx/spray.particles3d.yaml
      duration: 250ms
  - tag: cue.spray.effect
    once: true
    particles:
      file: fx/spray.effect.yaml
  - tag: cue.spray.override
    once: true
    particles:
      file: fx/spray.effect.yaml
      duration: 500ms
  - tag: cue.spray.puff
    once: true
    particles:
      file: fx/spray.particles.yaml
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tag            string
		first, settled [2]int // 2D and 3D particle counts after the first 100ms step and after the window
	}{
		{tag: "cue.spray.cue", first: [2]int{4, 0}, settled: [2]int{10, 0}},
		{tag: "cue.spray.cue3d", first: [2]int{0, 4}, settled: [2]int{0, 10}},
		{tag: "cue.spray.effect", first: [2]int{4, 4}, settled: [2]int{10, 10}},
		{tag: "cue.spray.override", first: [2]int{4, 4}, settled: [2]int{20, 20}},
		// Without a stated duration a continuous emitter still plays as one burst of round(40 * 0.15) particles.
		{tag: "cue.spray.puff", first: [2]int{6, 0}, settled: [2]int{6, 0}},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			r, err := cuefx.NewRunner(set, cuefx.Config{FS: sprayFS()})
			if err != nil {
				t.Fatal(err)
			}
			r.Dispatch(cues.Event{Tag: tc.tag, Target: "hero", Kind: cues.EventExecuted, Step: 1})
			r.Update(100 * time.Millisecond)
			if d2, d3 := emittedCounts(r); [2]int{d2, d3} != tc.first {
				t.Fatalf("after 100ms: particles (2D, 3D) = (%d, %d), want %v", d2, d3, tc.first)
			}
			for range 9 {
				r.Update(100 * time.Millisecond)
			}
			if d2, d3 := emittedCounts(r); [2]int{d2, d3} != tc.settled {
				t.Fatalf("after 1s: particles (2D, 3D) = (%d, %d), want %v", d2, d3, tc.settled)
			}
			if ps := r.PoolStats(); ps.OneShots == 0 {
				t.Fatalf("pool = %+v, want the one-shot emitters alive while their particles live", ps)
			}
			r.Update(10 * time.Second)
			if ps := r.PoolStats(); ps.OneShots != 0 || ps.Pooled != ps.Created {
				t.Fatalf("pool after particles expire = %+v, want every emitter pooled", ps)
			}
		})
	}
}

// TestCueSpawns3DEffectAtAttachPoint checks that a cue naming a 3D emitter or an effect with emitters3d spawns Emitter3D instances at the 3D attach point plus the cue, effect and emitter offsets, follows the attach point, and drains them back to the pool when the cue stops.
func TestCueSpawns3DEffectAtAttachPoint(t *testing.T) {
	fsys := fstest.MapFS{
		"fx/sparks.particles3d.yaml": {Data: []byte(`version: 1
position:
  y: 0.5
rate: 50
maxParticles: 64
lifetimeMin: 200ms
lifetimeMax: 200ms
speedMin: 1
speedMax: 2
turbulence:
  strength: 1
  scale: 0.5
`)},
		"fx/sparks.effect.yaml": {Data: []byte(`version: 1
emitters3d:
  - file: fx/sparks.particles3d.yaml
    offsetZ: 1
`)},
	}
	set, err := cues.Parse([]byte(`version: 1
cues:
  - tag: cue.status.sparks
    whileActive: true
    particles:
      file: fx/sparks.effect.yaml
      attach: hand
      offset:
        x: 1
        "y": 2
        z: 3
`))
	if err != nil {
		t.Fatal(err)
	}
	hand := math3d.Vec3{X: 10, Y: 0, Z: -5}
	r, err := cuefx.NewRunner(set, cuefx.Config{
		FS: fsys,
		ResolveAttach3D: func(target, attach string) (math3d.Vec3, bool) {
			return hand, target == "hero" && attach == "hand"
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	r.Dispatch(cues.Event{Tag: "cue.status.sparks", Target: "hero", Kind: cues.EventAdded, Step: 1})
	r.Update(100 * time.Millisecond)

	var got []*particles.Emitter3D
	r.ForEachEmitter3D(func(e *particles.Emitter3D) { got = append(got, e) })
	r.ForEachEmitter(func(*particles.Emitter) { t.Fatal("a 3D effect spawned a 2D emitter") })
	if len(got) != 1 {
		t.Fatalf("3D emitters = %d, want 1", len(got))
	}
	// Attach point + cue offset + effect offset + the emitter's own position.
	want := math3d.Vec3{X: 11, Y: 2.5, Z: -1}
	if got[0].Position != want {
		t.Fatalf("emitter position = %+v, want %+v", got[0].Position, want)
	}
	if got[0].Count() == 0 {
		t.Fatal("3D emitter has no particles after 100ms")
	}
	if p := got[0].ParticleWorldPos(0); !(p.Sub(want).Len() <= 1) {
		t.Fatalf("particle at %+v, want it near the emitter at %+v", p, want)
	}

	hand = math3d.Vec3{X: -4, Y: 1, Z: 0}
	r.Update(16 * time.Millisecond)
	if want := (math3d.Vec3{X: -3, Y: 3.5, Z: 4}); got[0].Position != want {
		t.Fatalf("emitter position after the attach point moved = %+v, want %+v", got[0].Position, want)
	}

	r.Dispatch(cues.Event{Tag: "cue.status.sparks", Target: "hero", Kind: cues.EventRemoved, Step: 2})
	if ps := r.PoolStats(); ps.Active != 0 || ps.Draining != 1 {
		t.Fatalf("pool after stop = %+v, want Active=0 Draining=1", ps)
	}
	r.Update(time.Second)
	if ps := r.PoolStats(); ps.Draining != 0 || ps.Pooled != 1 || ps.Created != 1 {
		t.Fatalf("pool after drain = %+v, want Draining=0 Pooled=1 Created=1", ps)
	}
}

// TestShakeRoutesThroughCameraImpulse checks that Config.Camera turns a shake cue into a translation-only camera impulse whose per-axis offset stays within Amplitude metres and ends after Duration, the same for the same event.
// TestCueRunsGPUDefinitionAtFallbackCap checks that a cue simulating a simulation: gpu 3D definition on the CPU runs it with fallbackMaxParticles in place of maxParticles, as scenes, effects and cutscenes do.
func TestCueRunsGPUDefinitionAtFallbackCap(t *testing.T) {
	fsys := fstest.MapFS{
		"fx/storm.particles3d.yaml": {Data: []byte(`version: 1
simulation: gpu
fallbackMaxParticles: 8
rate: 1000
maxParticles: 4096
lifetimeMin: 10s
lifetimeMax: 10s
`)},
	}
	set, err := cues.Parse([]byte(`version: 1
cues:
  - tag: cue.status.storm
    whileActive: true
    particles:
      file: fx/storm.particles3d.yaml
`))
	if err != nil {
		t.Fatal(err)
	}
	r, err := cuefx.NewRunner(set, cuefx.Config{FS: fsys})
	if err != nil {
		t.Fatal(err)
	}
	r.Dispatch(cues.Event{Tag: "cue.status.storm", Kind: cues.EventAdded, Step: 1})
	r.Update(100 * time.Millisecond)
	var got []*particles.Emitter3D
	r.ForEachEmitter3D(func(e *particles.Emitter3D) { got = append(got, e) })
	if len(got) != 1 {
		t.Fatalf("3D emitters = %d, want 1", len(got))
	}
	if got[0].MaxParticles != 8 || got[0].Count() != 8 {
		t.Fatalf("MaxParticles = %d, Count = %d, want both at fallbackMaxParticles 8", got[0].MaxParticles, got[0].Count())
	}
}

func TestShakeRoutesThroughCameraImpulse(t *testing.T) {
	set, err := cues.Parse([]byte(`version: 1
cues:
  - tag: cue.hit.heavy
    once: true
    shake:
      amplitude: 0.25
      duration: 200ms
`))
	if err != nil {
		t.Fatal(err)
	}
	run := func() []math3d.Vec3 {
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
		dir := camera.NewDirector3D(cam)
		dir.Add(camera.NewFixed3D("base", math3d.Vec3{Z: 5}, math3d.QuatIdentity()), 1)
		dir.Snap()
		r, err := cuefx.NewRunner(set, cuefx.Config{Camera: dir})
		if err != nil {
			t.Fatal(err)
		}
		r.Dispatch(cues.Event{Tag: "cue.hit.heavy", Target: "hero", Kind: cues.EventExecuted, Step: 7})
		if dir.ActiveImpulses() != 1 {
			t.Fatalf("ActiveImpulses = %d, want 1", dir.ActiveImpulses())
		}
		var offsets []math3d.Vec3
		moved := false
		for range 12 {
			dir.Step(16 * time.Millisecond)
			off := dir.ImpulseOffset3D()
			for _, v := range []float32{off.X, off.Y, off.Z} {
				if !(math.Abs(float64(v)) <= 0.25) {
					t.Fatalf("impulse offset %+v exceeds the 0.25 m amplitude", off)
				}
			}
			if off != (math3d.Vec3{}) {
				moved = true
			}
			if rot := dir.ImpulseRotation3D(); rot != (math3d.Vec3{}) {
				t.Fatalf("impulse rotation = %+v, want none", rot)
			}
			offsets = append(offsets, off)
		}
		if !moved {
			t.Fatal("shake cue did not move the camera")
		}
		dir.Step(16 * time.Millisecond)
		if dir.ActiveImpulses() != 0 || dir.ImpulseOffset3D() != (math3d.Vec3{}) {
			t.Fatalf("after 208ms: ActiveImpulses = %d offset = %+v, want the 200ms shake over", dir.ActiveImpulses(), dir.ImpulseOffset3D())
		}
		return offsets
	}
	a, b := run(), run()
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("step %d: offsets %+v and %+v differ for the same shake event", i, a[i], b[i])
		}
	}

	// An amplitude too small for a float32 must not reach the Director, which would replace an all-zero profile with its default shake.
	tiny, err := cues.Parse([]byte(`version: 1
cues:
  - tag: cue.hit.tiny
    once: true
    shake:
      amplitude: 1e-50
      duration: 200ms
`))
	if err != nil {
		t.Fatal(err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	dir := camera.NewDirector3D(cam)
	r, err := cuefx.NewRunner(tiny, cuefx.Config{Camera: dir})
	if err != nil {
		t.Fatal(err)
	}
	r.Dispatch(cues.Event{Tag: "cue.hit.tiny", Target: "hero", Kind: cues.EventExecuted, Step: 1})
	if n := dir.ActiveImpulses(); n != 0 {
		t.Fatalf("ActiveImpulses after a 1e-50 shake = %d, want 0", n)
	}
}

// TestFlashComposite pins the flash composite cues.Flash defines: an sRGB lerp toward the flash color by alpha times the color's own alpha, keeping the pixel's alpha, which sprite.Flash draws.
func TestFlashComposite(t *testing.T) {
	for _, tc := range []struct {
		name        string
		base, flash core.Color
		alpha       float32
		want        core.Color
	}{
		{"quarter", core.RGB(0x3388ff), core.RGB(0xff0000), 0.25, core.RGB(0x6666bf)},
		{"half white", core.RGB(0x000000), core.RGB(0xffffff), 0.5, core.RGB(0x808080)},
		{"keeps base alpha", core.Color(0x3388ff80), core.RGB(0xff0000), 0.25, core.Color(0x6666bf80)},
		{"flash color alpha scales the weight", core.RGB(0x3388ff), core.Color(0xff000080), 0.5, core.RGB(0x6666bf)},
		{"full", core.RGB(0x3388ff), core.RGB(0xff8800), 1, core.RGB(0xff8800)},
		{"over full clamps", core.RGB(0x3388ff), core.RGB(0xff8800), 3, core.RGB(0xff8800)},
		{"zero", core.RGB(0x3388ff), core.RGB(0xff8800), 0, core.RGB(0x3388ff)},
		{"NaN", core.RGB(0x3388ff), core.RGB(0xff8800), float32(math.NaN()), core.RGB(0x3388ff)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := cuefx.FlashComposite(tc.base, tc.flash, tc.alpha); got != tc.want {
				t.Fatalf("FlashComposite(%08x, %08x, %v) = %08x, want %08x", uint32(tc.base), uint32(tc.flash), tc.alpha, uint32(got), uint32(tc.want))
			}
		})
	}

	set, err := cues.Parse([]byte(`version: 1
cues:
  - tag: cue.hit.flash
    once: true
    flash:
      color: '#ff0000'
      duration: 100ms
`))
	if err != nil {
		t.Fatal(err)
	}
	r, err := cuefx.NewRunner(set, cuefx.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if f := r.SpriteFlash("hero"); f != (sprite.Flash{}) {
		t.Fatalf("SpriteFlash before the cue = %+v, want none", f)
	}
	r.Dispatch(cues.Event{Tag: "cue.hit.flash", Target: "hero", Kind: cues.EventExecuted, Step: 1})
	r.Update(75 * time.Millisecond)
	col, alpha, ok := r.FlashState("hero")
	if !ok || alpha != 0.25 {
		t.Fatalf("FlashState after 75ms of 100ms = (%v, %v), want alpha 0.25", alpha, ok)
	}

	base := core.RGB(0x3388ff)
	want := cuefx.FlashComposite(base, col, alpha)
	src := image.NewRGBA(image.Rect(0, 0, 1, 1))
	src.Set(0, 0, color.RGBA{R: 0x33, G: 0x88, B: 0xff, A: 0xff})
	fx := sprite.Effect{Flash: r.SpriteFlash("hero")}
	out, _ := fx.Apply(src, sprite.Frame{W: 1, H: 1})
	px := out.RGBAAt(0, 0)
	got := core.Color(uint32(px.R)<<24 | uint32(px.G)<<16 | uint32(px.B)<<8 | uint32(px.A))
	if got != want {
		t.Fatalf("sprite.Effect with SpriteFlash drew %08x, FlashComposite gives %08x", uint32(got), uint32(want))
	}
}
