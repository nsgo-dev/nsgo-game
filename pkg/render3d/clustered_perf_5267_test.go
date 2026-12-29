package render3d

import (
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestClusteredLightSystemStationaryCacheInvalidation(t *testing.T) {
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	dev := sr.Device()

	for _, fallback := range []bool{false, true} {
		name := "clustered"
		if fallback {
			name = "fallback"
		}
		t.Run(name, func(t *testing.T) {
			cfg := DefaultClusterConfig()
			cfg.ForceFallback = fallback
			sys, err := NewClusteredLightSystem(nil, dev, cfg)
			if err != nil {
				t.Fatalf("NewClusteredLightSystem: %v", err)
			}
			t.Cleanup(func() { _ = sys.Close() })

			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 10, Z: 16}, math3d.DegToRad(50), 16.0/9.0, 0.5, 100)
			cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
			rig := LightRig{
				Ambient: AmbientLight{Color: math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1}, Intensity: 0.5},
				Directional: []DirectionalLight{{
					Direction: math3d.Vec3{X: 0, Y: -1, Z: 0},
					Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
					Intensity: 1.0,
				}},
			}
			lights := makeBenchClusterLights(16)

			// 1. CPU-only update followed by GPU update must NOT skip the first GPU upload.
			stats0, err := sys.UpdateCamera(nil, cam, 1280, 720, rig, lights)
			if err != nil {
				t.Fatalf("CPU-only UpdateCamera: %v", err)
			}
			if sys.cache.uploaded {
				t.Fatal("cache.uploaded should be false after CPU-only UpdateCamera")
			}
			stats1, err := sys.UpdateCamera(dev, cam, 1280, 720, rig, lights)
			if err != nil {
				t.Fatalf("first GPU UpdateCamera: %v", err)
			}
			if stats1 != stats0 {
				t.Fatalf("GPU stats %+v != CPU stats %+v", stats1, stats0)
			}
			if !sys.cache.uploaded {
				t.Fatal("cache.uploaded should be true after GPU UpdateCamera")
			}

			// 2. Stationary GPU call must hit cache: 0 allocs and grid.assignSeq unchanged.
			var seqBefore uint64
			if !fallback {
				seqBefore = sys.grid.assignSeq
			}
			allocs := testing.AllocsPerRun(20, func() {
				st, err := sys.UpdateCamera(dev, cam, 1280, 720, rig, lights)
				if err != nil || st != stats1 {
					t.Fatalf("stationary UpdateCamera: st=%+v err=%v", st, err)
				}
			})
			if allocs != 0 {
				t.Fatalf("stationary UpdateCamera allocated %v times/op, want 0", allocs)
			}
			if !fallback && sys.grid.assignSeq != seqBefore {
				t.Fatalf("stationary UpdateCamera re-ran AssignLights: seq %d -> %d", seqBefore, sys.grid.assignSeq)
			}

			// 3. Camera movement must invalidate cache.
			cam.Pos.X += 0.25
			if _, err := sys.UpdateCamera(dev, cam, 1280, 720, rig, lights); err != nil {
				t.Fatalf("moved camera UpdateCamera: %v", err)
			}
			if !fallback && sys.grid.assignSeq == seqBefore {
				t.Fatal("camera move did not invalidate cache")
			}
			if !fallback {
				seqBefore = sys.grid.assignSeq
			}

			// 4. Viewport change must invalidate cache.
			if _, err := sys.UpdateCamera(dev, cam, 1281, 720, rig, lights); err != nil {
				t.Fatalf("viewport change UpdateCamera: %v", err)
			}
			if !fallback && sys.grid.assignSeq == seqBefore {
				t.Fatal("viewport change did not invalidate cache")
			}
			if !fallback {
				seqBefore = sys.grid.assignSeq
			}

			// 5. In-place mutation of caller's lights slice must invalidate cache.
			lights[0].Position.X += 0.5
			if _, err := sys.UpdateCamera(dev, cam, 1281, 720, rig, lights); err != nil {
				t.Fatalf("in-place light mutation UpdateCamera: %v", err)
			}
			if !fallback && sys.grid.assignSeq == seqBefore {
				t.Fatal("in-place light mutation did not invalidate cache")
			}
			if !fallback {
				seqBefore = sys.grid.assignSeq
			}

			// 6. Signed-zero distinction (-0.0 vs +0.0) must invalidate cache.
			negZero := float32(math.Copysign(0, -1))
			lights[0].Position.Y = 0.0
			if _, err := sys.UpdateCamera(dev, cam, 1281, 720, rig, lights); err != nil {
				t.Fatalf("pos zero UpdateCamera: %v", err)
			}
			if !fallback {
				seqBefore = sys.grid.assignSeq
			}
			lights[0].Position.Y = negZero
			if _, err := sys.UpdateCamera(dev, cam, 1281, 720, rig, lights); err != nil {
				t.Fatalf("neg zero UpdateCamera: %v", err)
			}
			if !fallback && sys.grid.assignSeq == seqBefore {
				t.Fatal("signed zero change did not invalidate cache")
			}
			if !fallback {
				seqBefore = sys.grid.assignSeq
			}

			// 7. SpotShadowTiles nil vs empty non-nil slice must invalidate cache.
			rig.SpotShadowTiles = []int32{}
			if _, err := sys.UpdateCamera(dev, cam, 1281, 720, rig, lights); err != nil {
				t.Fatalf("non-nil empty SpotShadowTiles UpdateCamera: %v", err)
			}
			if !fallback && sys.grid.assignSeq == seqBefore {
				t.Fatal("SpotShadowTiles nil -> non-nil empty did not invalidate cache")
			}
			if !fallback {
				seqBefore = sys.grid.assignSeq
			}

			// 8. Validation errors after a valid cached call must still fail and leave cache intact.
			badLights := append([]ClusterLight(nil), lights...)
			badLights[0].Range = 0
			if _, err := sys.UpdateCamera(dev, cam, 1281, 720, rig, badLights); !errors.Is(err, ErrInvalidClusterLight) {
				t.Fatalf("expected ErrInvalidClusterLight, got %v", err)
			}
			if !fallback && sys.grid.assignSeq != seqBefore {
				t.Fatal("failed validation mutated grid")
			}

			// 9. Direct Grid().AssignLights call behind ClusteredLightSystem's back must invalidate cache.
			if !fallback {
				sys.Grid().AssignLights(cam.ViewMatrix(), cam.ProjMatrix(), 0.5, 100, nil)
				seqAfterDirect := sys.grid.assignSeq
				st, err := sys.UpdateCamera(dev, cam, 1281, 720, rig, lights)
				if err != nil {
					t.Fatalf("UpdateCamera after direct Grid().AssignLights: %v", err)
				}
				if sys.grid.assignSeq == seqAfterDirect {
					t.Fatal("direct Grid().AssignLights did not invalidate cache")
				}
				if st.InputLights != len(lights) {
					t.Fatalf("InputLights = %d, want %d", st.InputLights, len(lights))
				}

				// 10. Transition to 0 lights and back must update cellsZeroUploaded cleanly.
				if _, err := sys.UpdateCamera(dev, cam, 1281, 720, rig, nil); err != nil {
					t.Fatalf("zero lights UpdateCamera: %v", err)
				}
				if !sys.cellsZeroUploaded {
					t.Fatal("expected cellsZeroUploaded == true after 0-light upload")
				}
				if _, err := sys.UpdateCamera(dev, cam, 1281, 720, rig, lights); err != nil {
					t.Fatalf("restored lights UpdateCamera: %v", err)
				}
				if sys.cellsZeroUploaded {
					t.Fatal("expected cellsZeroUploaded == false after non-zero light upload")
				}
			}
		})
	}
}

func makeBenchClusterLights(n int) []ClusterLight {
	lights := make([]ClusterLight, n)
	for i := range n {
		x := float32(i%16-8) * 3.0
		z := -float32(i/16)*3.0 - 2.0
		y := float32(1.5) + float32(i%3)*1.2
		col := math3d.Vec3{
			X: 0.4 + 0.6*float32((i*7)%11)/10.0,
			Y: 0.4 + 0.6*float32((i*5)%11)/10.0,
			Z: 0.4 + 0.6*float32((i*3)%11)/10.0,
		}
		if i%4 == 0 {
			dir := math3d.Vec3{X: 0.1, Y: -1, Z: 0.05}.Norm()
			lights[i] = NewSpotClusterLight(math3d.Vec3{X: x, Y: y + 2, Z: z}, dir, col, 6.0, 12.0, math3d.DegToRad(20), math3d.DegToRad(35))
		} else {
			lights[i] = NewPointClusterLight(math3d.Vec3{X: x, Y: y, Z: z}, col, 4.0, 8.0)
		}
	}
	return lights
}

// BenchmarkClusteredLightSystemUpdateCameraStationary measures steady-state
// UpdateCamera cost when camera, viewport, rig, and local lights are unchanged.
func BenchmarkClusteredLightSystemUpdateCameraStationary(b *testing.B) {
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	b.Cleanup(sr.Close)
	dev := sr.Device()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 14, Z: 18}, math3d.DegToRad(50), 16.0/9.0, 0.5, 120)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: -10}, math3d.Vec3Up())
	rig := LightRig{
		Ambient: AmbientLight{Color: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.25}, Intensity: 0.5},
		Directional: []DirectionalLight{{
			Direction: math3d.Vec3{X: -0.4, Y: -0.8, Z: -0.3}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
			Intensity: 1.8,
		}},
	}

	for _, tc := range []struct {
		name     string
		fallback bool
		nLights  int
	}{
		{"clustered/lights=0", false, 0},
		{"clustered/lights=64", false, 64},
		{"clustered/lights=256", false, 256},
		{"fallback/lights=64", true, 64},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cfg := DefaultClusterConfig()
			cfg.ForceFallback = tc.fallback
			sys, err := NewClusteredLightSystem(nil, dev, cfg)
			if err != nil {
				b.Fatalf("NewClusteredLightSystem: %v", err)
			}
			b.Cleanup(func() { _ = sys.Close() })
			lights := makeBenchClusterLights(tc.nLights)

			if _, err := sys.UpdateCamera(dev, cam, 1280, 720, rig, lights); err != nil {
				b.Fatalf("warmup UpdateCamera: %v", err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if _, err := sys.UpdateCamera(dev, cam, 1280, 720, rig, lights); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkClusteredLightSystemUpdateCameraMoving verifies that camera-moving frames
// do not regress when caching is enabled.
func BenchmarkClusteredLightSystemUpdateCameraMoving(b *testing.B) {
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	b.Cleanup(sr.Close)
	dev := sr.Device()

	sys, err := NewClusteredLightSystem(nil, dev, DefaultClusterConfig())
	if err != nil {
		b.Fatalf("NewClusteredLightSystem: %v", err)
	}
	b.Cleanup(func() { _ = sys.Close() })

	rig := LightRig{
		Ambient: AmbientLight{Color: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.25}, Intensity: 0.5},
	}
	lights := makeBenchClusterLights(64)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 14, Z: 18}, math3d.DegToRad(50), 16.0/9.0, 0.5, 120)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: -10}, math3d.Vec3Up())

	if _, err := sys.UpdateCamera(dev, cam, 1280, 720, rig, lights); err != nil {
		b.Fatalf("warmup: %v", err)
	}

	step := 0
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		step++
		cam.Pos.X = float32(step%100) * 0.05
		if _, err := sys.UpdateCamera(dev, cam, 1280, 720, rig, lights); err != nil {
			b.Fatal(err)
		}
	}
	_ = fmt.Sprintf("")
}
