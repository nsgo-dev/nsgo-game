package entities_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

type benchPos struct{ X, Y float32 }
type benchVel struct{ X, Y float32 }
type benchDead struct{}

// BenchmarkEach2Without5000 measures the exclusion-filter path over a crowd of 5,000 entities, half of them excluded.
func BenchmarkEach2Without5000(b *testing.B) {
	w := entities.NewWorld()
	const n = 5000
	for i := range n {
		e := w.Spawn()
		entities.Set(w, e, benchPos{X: float32(i), Y: float32(i % 97)})
		entities.Set(w, e, benchVel{X: 1, Y: -1})
		if i%2 == 0 {
			entities.Set(w, e, benchDead{})
		}
	}
	sum := float32(0)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		entities.Each2Without[benchPos, benchVel, benchDead](w, func(_ entities.Entity, p *benchPos, v *benchVel) bool {
			sum += p.X + v.X
			return true
		})
	}
	if sum == 0 {
		b.Fatal("no entity was visited")
	}
}

func lodBenchWorld(b *testing.B) (*entities.World, *entities.LODSystem, []entities.Viewer) {
	b.Helper()
	w := entities.NewWorld()
	const n = 5000
	for i := range n {
		e := w.Spawn()
		entities.Set(w, e, entities.NewTransform2D(float32((i*17)%400), float32((i*29)%400)))
		entities.Set(w, e, entities.LOD{})
	}
	sys := entities.NewLODSystem(entities.LODSystemOptions{
		Bands:      []entities.LODBand{{MaxDistance: 30, Level: 0}, {MaxDistance: 90, Level: 1}, {MaxDistance: 200, Level: 2}},
		Hysteresis: 0.1,
		Caps:       []int{1000, 2000},
		Cadence:    []int{1, 2, 4},
	})
	return w, sys, []entities.Viewer{{X: 100, Y: 100}, {X: 300, Y: 300}}
}

// BenchmarkLODSystemUpdate5000 measures distance resolution, hysteresis and both caps for 5,000 entities per step.
func BenchmarkLODSystemUpdate5000(b *testing.B) {
	w, sys, viewers := lodBenchWorld(b)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sys.Update(w, viewers)
	}
}

// BenchmarkLODSystemUpdate5000Uncapped measures only distance resolution and hysteresis, without the cap pass.
func BenchmarkLODSystemUpdate5000Uncapped(b *testing.B) {
	w, _, viewers := lodBenchWorld(b)
	sys := entities.NewLODSystem(entities.LODSystemOptions{
		Bands:      []entities.LODBand{{MaxDistance: 30, Level: 0}, {MaxDistance: 90, Level: 1}, {MaxDistance: 200, Level: 2}},
		Hysteresis: 0.1,
	})
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sys.Update(w, viewers)
	}
}

// BenchmarkCrowd5000FullRate measures the same per-entity integration for all 5,000 agents on every step.
func BenchmarkCrowd5000FullRate(b *testing.B) {
	w, _, _ := lodBenchWorld(b)
	const dt = time.Second / 60
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		entities.Each2[entities.Transform2D, entities.LOD](w, func(_ entities.Entity, tr *entities.Transform2D, _ *entities.LOD) bool {
			benchIntegrate(tr, dt)
			return true
		})
	}
}

// BenchmarkCrowd5000LOD measures the same crowd resolving levels every step and integrating only the agents each level makes due: the comparison against BenchmarkCrowd5000FullRate is the frame-time gain of simulation LOD.
func BenchmarkCrowd5000LOD(b *testing.B) {
	w, sys, viewers := lodBenchWorld(b)
	const dt = time.Second / 60
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sys.Update(w, viewers)
		sys.Simulate(w, dt, func(w *entities.World, e entities.Entity, _ *entities.LOD, elapsed time.Duration) {
			if tr, ok := entities.Get[entities.Transform2D](w, e); ok {
				benchIntegrate(tr, elapsed)
			}
		})
	}
}

// benchIntegrate is a stand-in for one agent's steering, avoidance sampling and movement update. Its cost is calibrated to the per-unit cost BenchmarkCrowdStep1000 measures in pkg/rts (about 4 us per unit on the benchmark machine): a loop of square roots and sines stands in for flow-field sampling and neighbor steering, then the agent integrates over dt.
func benchIntegrate(tr *entities.Transform2D, dt time.Duration) {
	s := float32(dt) / float32(time.Second)
	x, y := tr.X+1, tr.Y+1
	for range 128 {
		x = float32(math.Sqrt(float64(x*x+y*y))) + 0.5
		y = float32(math.Sin(float64(y))) + 0.25
	}
	tr.X += x * s
	tr.Y += y * s
}

func TestLODCadenceDoesLessWorkThanFullRate(t *testing.T) {
	w, sys, viewers := createCrowd(t, 5000)
	full, scheduled := 0, 0
	const steps = 8
	const dt = time.Second / 60
	for range steps {
		entities.Each2[entities.Transform2D, entities.LOD](w, func(_ entities.Entity, _ *entities.Transform2D, _ *entities.LOD) bool {
			full++
			return true
		})
		sys.Update(w, viewers)
		scheduled += sys.Simulate(w, dt, func(*entities.World, entities.Entity, *entities.LOD, time.Duration) {})
	}
	if scheduled >= full {
		t.Fatalf("LOD cadence updated %d agents over %d steps, want fewer than the %d full-rate updates", scheduled, steps, full)
	}
	if scheduled == 0 {
		t.Fatal("LOD cadence never updated an agent")
	}
}

func createCrowd(t *testing.T, n int) (*entities.World, *entities.LODSystem, []entities.Viewer) {
	t.Helper()
	w := entities.NewWorld()
	for i := range n {
		e := w.Spawn()
		entities.Set(w, e, entities.NewTransform2D(float32((i*17)%400), float32((i*29)%400)))
		entities.Set(w, e, entities.LOD{})
	}
	sys := entities.NewLODSystem(entities.LODSystemOptions{
		Bands:      []entities.LODBand{{MaxDistance: 30, Level: 0}, {MaxDistance: 90, Level: 1}, {MaxDistance: 200, Level: 2}},
		Hysteresis: 0.1,
		Caps:       []int{1000, 2000},
		Cadence:    []int{1, 2, 4},
	})
	return w, sys, []entities.Viewer{{X: 100, Y: 100}, {X: 300, Y: 300}}
}
