package gpuxpbd

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo/gpu"
	_ "github.com/nsgo-dev/nsgo/gpu/headless"
)

// benchCloth is the #4988 reproduction: an n x n cloth sheet with distance and bending constraints and its two top corners pinned, rendered with smooth normals. With tethers, every free particle also gets a MaxOnly distance constraint to the nearer pinned corner, as long-range attachments do (#4994).
func benchCloth(n int, tethers bool) (*physics3d.SoftWorld, physics3d.ClothGrid) {
	sw := physics3d.NewSoftWorld()
	sw.Damping = 0.04
	sw.Substeps = 4
	sw.Iterations = 4
	g := sw.AddCloth(physics3d.ClothConfig{
		Origin: physics3d.Vec3{X: -1, Y: 2.2, Z: -1}, Width: 2, Height: 2, Cols: n, Rows: n,
		TotalMass: 1, ParticleRadius: 0.01, StretchCompliance: 1e-5, BendCompliance: 0.5,
		PinTopLeft: true, PinTopRight: true, Friction: 0.6,
	})
	if tethers {
		pins := [2]int{g.Index(0, 0), g.Index(n, 0)}
		for r := 1; r <= n; r++ {
			for c := 0; c <= n; c++ {
				pin := pins[c*2/(n+1)]
				i := g.Index(c, r)
				d := sw.Particles[i].Pos.Sub(sw.Particles[pin].Pos).Len()
				sw.Distances = append(sw.Distances, physics3d.DistanceConstraint{A: pin, B: i, RestLength: d, MaxOnly: true})
			}
		}
	}
	return sw, g
}

// dispatchesPerStep counts the compute dispatches Simulate records for one Step.
func (s *GPUSoftSim) dispatchesPerStep() int {
	perSubstep := 2 + s.iterations*(len(s.distBatches)+len(s.bendBatches))
	if max(s.nDist, s.nBend) > 0 {
		perSubstep++
	}
	if len(s.spheres) > 0 || len(s.planes) > 0 || len(s.meshTris) > 0 {
		perSubstep += s.iterations
	}
	n := s.substeps*perSubstep + 1
	if s.nTris > 0 {
		n++
	}
	return n
}

// BenchmarkGPUSoftSimStepHardware times Step and Submit on the host's hardware GPU, waiting for the GPU at the end, so ns/op is GPU time per step. Run it with -benchtime=60x to match the issue's 60 steps.
func BenchmarkGPUSoftSimStepHardware(b *testing.B) {
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		b.Skip(err)
	}
	defer hw.Close()
	dev := hw.Device()
	if !dev.SupportsCompute() {
		b.Skip("hardware GPU has no compute")
	}
	for _, fx := range []struct {
		n       int
		tethers bool
	}{{128, false}, {256, false}, {256, true}} {
		name := fmt.Sprintf("%dx%d", fx.n, fx.n)
		if fx.tethers {
			name += "-tethers"
		}
		b.Run(name, func(b *testing.B) {
			sw, g := benchCloth(fx.n, fx.tethers)
			s, err := NewGPUSoftSim(nil, dev, sw, Options{Triangles: g.Triangles()})
			if err != nil {
				b.Fatal(err)
			}
			defer s.Close()
			step := func() {
				enc := dev.BeginEncoder()
				if err := s.Step(enc, time.Second/60); err != nil {
					b.Fatal(err)
				}
				dev.Submit(enc.Finish())
			}
			for range 5 {
				step()
			}
			hw.WaitIdle()
			b.ResetTimer()
			for range b.N {
				step()
			}
			hw.WaitIdle()
			b.StopTimer()
			if err := hw.LastError(); err != nil {
				b.Fatal(err)
			}
			b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N)/float64(s.nParticles), "ns/particle")
			b.ReportMetric(float64(s.dispatchesPerStep()), "dispatches/step")
			b.ReportMetric(float64(len(s.distBatches)+len(s.bendBatches)), "colours")
		})
	}
}
