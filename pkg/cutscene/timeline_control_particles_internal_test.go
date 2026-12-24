package cutscene

import (
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestControlParticlesNon60HzStepCountO1(t *testing.T) {
	const clipDur = 60 * time.Second

	fsys := fstest.MapFS{
		"fx/sparks.particles.yaml":     {Data: []byte("version: 1\nseed: 7\nrate: 30\nlifetimeMin: 0.5s\nlifetimeMax: 0.5s\nspeedMin: 10\nspeedMax: 20\n")},
		"fx/sparks3d.particles3d.yaml": {Data: []byte("version: 1\nseed: 7\nrate: 30\nlifetimeMin: 0.5s\nlifetimeMax: 0.5s\nspeedMin: 1\nspeedMax: 2\n")},
	}

	c2D := Cutscene{
		Version: 2,
		Kind:    KindTimeline,
		Length:  Duration(clipDur),
		Tracks: []Track{{
			Kind: TrackControl,
			Clips: []Clip{{
				Start:     0,
				Duration:  Duration(clipDur),
				Particles: "fx/sparks.particles.yaml",
			}},
		}},
	}
	c3D, err := Parse([]byte(`version: 2
kind: timeline
length: 60s
tracks:
  - kind: control
    clips:
      - start: 0s
        duration: 60s
        particles3d: fx/sparks3d.particles3d.yaml
`))
	if err != nil {
		t.Fatalf("Parse 3D: %v", err)
	}

	checkRate := func(t *testing.T, name string, c Cutscene, is3D bool, dts []time.Duration, maxPerFrame uint64) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			tl, err := NewTimelinePlayer(c, TimelineTarget{FS: fsys})
			if err != nil {
				t.Fatalf("NewTimelinePlayer: %v", err)
			}
			getSteps := func() uint64 {
				if is3D {
					return tl.controlParticles3D[0].stepCount
				}
				return tl.controlParticles[0].stepCount
			}

			tl.Play()
			var prev uint64
			for i := 0; tl.Playing() && !tl.Done(); i++ {
				dt := dts[i%len(dts)]
				tl.Update(dt)
				cur := getSteps()
				delta := cur - prev
				if delta > maxPerFrame {
					t.Fatalf("frame %d (t=%v): emitter stepped %d times, want <= %d (O(1) per frame)", i, tl.Time(), delta, maxPerFrame)
				}
				prev = cur
			}
			if got := getSteps(); got != maxControlParticleSimSteps {
				t.Fatalf("total steps over 60s = %d, want %d", got, maxControlParticleSimSteps)
			}

			// Zero / negative dt and repeated Seek to the same timestamp perform 0 extra steps.
			tl.Seek(1234 * time.Millisecond)
			before := getSteps()
			tl.Seek(1234 * time.Millisecond)
			tl.Update(0)
			tl.Update(-time.Second)
			if after := getSteps(); after != before {
				t.Fatalf("redundant Seek / non-positive Update stepped %d times, want 0", after-before)
			}
		})
	}

	checkRate(t, "2D_120Hz", c2D, false, []time.Duration{time.Second / 120}, 1)
	checkRate(t, "2D_144Hz", c2D, false, []time.Duration{time.Second / 144}, 1)
	checkRate(t, "2D_variable_dt", c2D, false, []time.Duration{11 * time.Millisecond, 13 * time.Millisecond, 19 * time.Millisecond, 7 * time.Millisecond}, 2)
	checkRate(t, "3D_120Hz", c3D, true, []time.Duration{time.Second / 120}, 1)
	checkRate(t, "3D_144Hz", c3D, true, []time.Duration{time.Second / 144}, 1)
	checkRate(t, "3D_variable_dt", c3D, true, []time.Duration{11 * time.Millisecond, 13 * time.Millisecond, 19 * time.Millisecond, 7 * time.Millisecond}, 2)

	t.Run("huge forward Seek is capped at maxControlParticleSimSteps", func(t *testing.T) {
		huge := Cutscene{
			Version: 2,
			Kind:    KindTimeline,
			Length:  Duration(10000 * time.Hour),
			Tracks: []Track{{
				Kind: TrackControl,
				Clips: []Clip{{
					Start:     0,
					Duration:  Duration(10000 * time.Hour),
					Particles: "fx/sparks.particles.yaml",
				}},
			}},
		}
		tl, err := NewTimelinePlayer(huge, TimelineTarget{FS: fsys})
		if err != nil {
			t.Fatal(err)
		}
		tl.Seek(10000 * time.Hour)
		if got := tl.controlParticles[0].stepCount; got != maxControlParticleSimSteps {
			t.Fatalf("huge Seek stepCount = %d, want %d", got, maxControlParticleSimSteps)
		}
	})
}

func TestDocWorldTransform2DCycleAndEdgeCases(t *testing.T) {
	a := &sceneformat.ObjectDoc{ID: "a", X: 10, Y: 20}
	b := &sceneformat.ObjectDoc{ID: "b", X: 5, Y: -3}
	p := &TimelinePlayer{
		docObjects: map[string]*sceneformat.ObjectDoc{"a": a, "b": b},
		docParents: map[string]*sceneformat.ObjectDoc{"a": b, "b": a},
	}
	// Cycle a -> b -> a must terminate cleanly without hanging.
	got := p.docWorldTransform2D("a")
	want := b.LocalTransform().Mul(a.LocalTransform())
	if !got.ApproxEqual(want, 1e-5) {
		t.Fatalf("cyclic docWorldTransform2D = %+v, want %+v", got, want)
	}

	// Self-cycle terminates cleanly.
	p.docParents["a"] = a
	gotSelf := p.docWorldTransform2D("a")
	if !gotSelf.ApproxEqual(a.LocalTransform(), 1e-5) {
		t.Fatalf("self-cyclic docWorldTransform2D = %+v, want %+v", gotSelf, a.LocalTransform())
	}

	// Missing object returns identity.
	if id := p.docWorldTransform2D("missing"); !id.ApproxEqual(math2d.Identity(), 1e-5) {
		t.Fatalf("missing docWorldTransform2D = %+v, want identity", id)
	}

	// Zero-scale / degenerate matrices produce finite rotation without NaN.
	if r := affineRotation2D(math2d.Affine{}); r != 0 {
		t.Fatalf("zero affine rotation = %v, want 0", r)
	}
	if r := affineRotation2D(math2d.Affine{C: -2, D: 0}); !(math.Abs(float64(r-float32(math.Pi/2))) <= 1e-5) {
		t.Fatalf("zero-X-scale affine rotation = %v, want pi/2", r)
	}
	if r := affineRotation2D(math2d.Affine{A: float32(math.NaN()), B: 1}); r != 0 {
		t.Fatalf("NaN affine rotation = %v, want 0", r)
	}
}
