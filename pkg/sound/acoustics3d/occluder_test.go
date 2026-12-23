package acoustics3d_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo-game/pkg/sound/acoustics3d"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func p3v(x, y, z float32) physics3d.Vec3 { return physics3d.Vec3{X: x, Y: y, Z: z} }

func addStaticWallBox(w *physics3d.World, tag string, center, halfExtents physics3d.Vec3, layer physics3d.LayerMask) *physics3d.Body {
	return w.AddBody(physics3d.Body{
		Tag:    tag,
		Pos:    center,
		Static: true,
		Layer:  layer,
		Shape:  physics3d.BoxShape(physics3d.Box{HalfExtents: halfExtents}),
	})
}

type noopPCMOut struct {
	render func([]float32) int
}

func (noopPCMOut) Start() error { return nil }
func (noopPCMOut) Pause()       {}
func (noopPCMOut) Close()       {}

func TestPhysics3DOccluderWallThicknessTriggersLayersAndEarlyRays(t *testing.T) {
	w := physics3d.NewWorld()
	wallLayer := physics3d.LayerBit(0)
	otherLayer := physics3d.LayerBit(1)

	addStaticWallBox(w, "concrete_wall", p3v(0, 0, -4), p3v(6, 4, 0.2), wallLayer)
	addStaticWallBox(w, "wood_wall", p3v(0, 0, -7), p3v(6, 4, 0.8), wallLayer)
	w.AddBody(physics3d.Body{
		Tag:       "trigger_zone",
		Pos:       p3v(0, 0, -2),
		Static:    true,
		IsTrigger: true,
		Layer:     wallLayer,
		Shape:     physics3d.BoxShape(physics3d.Box{HalfExtents: p3v(6, 4, 0.5)}),
	})
	addStaticWallBox(w, "other_layer", p3v(0, 0, -1), p3v(6, 4, 0.2), otherLayer)

	occ := acoustics3d.NewPhysics3DOccluder(w, wallLayer, func(h physics3d.RaycastHit) sound.AcousticMaterial {
		if h.Body != nil {
			switch h.Body.Tag {
			case "concrete_wall":
				return sound.AcousticMaterialConcrete
			case "wood_wall":
				return sound.AcousticMaterialWood
			}
		}
		return sound.DefaultAcousticMaterial()
	})

	clearHit := occ.TraceOcclusion(sound.V3(0, 0, 0), sound.V3(0, 0, -3))
	if clearHit.Hit || clearHit.WallCount != 0 || clearHit.HitFraction != 1 {
		t.Fatalf("expected clear hit through trigger/other-layer, got %+v", clearHit)
	}

	oneHit := occ.TraceOcclusion(sound.V3(0, 0, 0), sound.V3(0, 0, -5))
	if !oneHit.Hit || oneHit.WallCount != 1 || !(math.Abs(float64(oneHit.Thickness-0.4)) <= 0.05) {
		t.Fatalf("oneHit = %+v, want Hit=true WallCount=1 Thickness~0.4", oneHit)
	}
	if oneHit.Material != sound.AcousticMaterialConcrete {
		t.Fatalf("oneHit.Material = %+v, want concrete", oneHit.Material)
	}

	twoHit := occ.TraceOcclusion(sound.V3(0, 0, 0), sound.V3(0, 0, -10))
	if !twoHit.Hit || twoHit.WallCount != 2 || !(math.Abs(float64(twoHit.Thickness-2.0)) <= 0.1) {
		t.Fatalf("twoHit = %+v, want Hit=true WallCount=2 Thickness~2.0", twoHit)
	}
	if twoHit.Material.LowPassHz != sound.AcousticMaterialConcrete.LowPassHz {
		t.Fatalf("twoHit.Material.LowPassHz = %v, want %v", twoHit.Material.LowPassHz, sound.AcousticMaterialConcrete.LowPassHz)
	}

	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	if h := occ.TraceOcclusion(sound.V3(nan, 0, 0), sound.V3(0, 0, -5)); h.Hit {
		t.Fatalf("NaN ray reported hit: %+v", h)
	}
	if h := occ.TraceOcclusion(sound.V3(0, 0, 0), sound.V3(0, 0, inf)); h.Hit {
		t.Fatalf("Inf ray reported hit: %+v", h)
	}

	// Ray-driven early reflections in a 4-wall room -> closest wall at 3.43m gives ~20ms delay.
	room := physics3d.NewWorld()
	addStaticWallBox(room, "left", p3v(-3.43-0.25, 0, 0), p3v(0.25, 4, 8), physics3d.LayerAll)
	addStaticWallBox(room, "right", p3v(3.43+0.25, 0, 0), p3v(0.25, 4, 8), physics3d.LayerAll)
	addStaticWallBox(room, "front", p3v(0, 0, -5.145-0.25), p3v(8, 4, 0.25), physics3d.LayerAll)
	addStaticWallBox(room, "back", p3v(0, 0, 5.145+0.25), p3v(8, 4, 0.25), physics3d.LayerAll)
	roomOcc := acoustics3d.NewPhysics3DOccluder(room, 0, func(physics3d.RaycastHit) sound.AcousticMaterial {
		return sound.AcousticMaterialConcrete
	})
	listener := sound.Listener3D{Position: sound.V3(0, 0, 0), Forward: sound.V3(0, 0, -1), Up: sound.V3(0, 1, 0)}
	rayTaps := sound.ComputeRayEarlyReflections(roomOcc, listener, 12, 0.25, sound.DefaultSpeedOfSound, 6)
	if len(rayTaps) < 4 || len(rayTaps) > 6 {
		t.Fatalf("rayTaps len = %d, want in [4, 6]", len(rayTaps))
	}
	if !(math.Abs(rayTaps[0].Delay.Seconds()-0.020) <= 0.002) {
		t.Fatalf("closest ray reflection delay = %v, want ~20ms", rayTaps[0].Delay)
	}
}

func TestPhysics3DPlayback3DWallOcclusionAndPortalEndToEnd(t *testing.T) {
	const sr = 48000
	var mixer *sound.Mixer
	var out *noopPCMOut
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		mixer, err = sound.NewRealtimeMixer(cx, "acoustics3d_e2e", sound.SoftwareOutputOptions{
			SampleRate: sr,
			Channels:   2,
			OpenOutput: func(_ *core.Scope, cfg audio.OutputConfig) (sound.PCMOutput, error) {
				out = &noopPCMOut{render: cfg.Render}
				return out, nil
			},
		})
		if err != nil {
			t.Errorf("NewRealtimeMixer: %v", err)
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true}))

	world := physics3d.NewWorld()
	addStaticWallBox(world, "concrete", p3v(0, 0, -5), p3v(10, 4, 0.25), physics3d.LayerAll)
	occ := acoustics3d.NewPhysics3DOccluder(world, physics3d.LayerAll, func(physics3d.RaycastHit) sound.AcousticMaterial {
		return sound.AcousticMaterialConcrete
	})
	eng := sound.NewAcousticEngine(sound.AcousticConfig{
		Occluder:   occ,
		SmoothTime: 40 * time.Millisecond,
	})
	mixer.SetZones("outdoor",
		sound.Zone{Name: "roomA", Shape: sound.BoxZone{Min: sound.V3(-10, -4, -5), Max: sound.V3(10, 4, 5)}, Bus: "roomA"},
		sound.Zone{Name: "roomB", Shape: sound.BoxZone{Min: sound.V3(-10, -4, -15), Max: sound.V3(10, 4, -5)}, Bus: "roomB"},
	)
	eng.AddPortal(sound.AcousticPortal{
		ID:       "door",
		ZoneA:    "roomA",
		ZoneB:    "roomB",
		Position: sound.V3(4, 0, -5),
		Width:    2,
		Height:   3,
		Openness: 0,
	})
	mixer.SetAcoustics(eng)
	mixer.SetListener3D(sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     1,
		Far:      60,
	})

	samples := make([]float64, 4096)
	for i := range samples {
		samples[i] = 0.7 * math.Sin(2*math.Pi*4000*float64(i)/sr)
	}
	fx := mixer.PCMEffect(sound.PCM{Samples: samples, SampleRate: sr, Channels: 1}, "sfx", 4)
	pb := fx.Play3D(sound.V3(-4, 0, -8), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{})
	if !pb.Playing() {
		t.Fatal("Playback3D did not start")
	}

	for range 20 {
		mixer.StepAcoustics(20 * time.Millisecond)
	}
	if !(pb.Pan() < -0.3 && pb.CutoffHz() > 400 && pb.CutoffHz() < 600) {
		t.Fatalf("closed portal behind concrete wall: pan=%v cutoff=%v", pb.Pan(), pb.CutoffHz())
	}

	eng.SetPortalOpenness("door", 1.0)
	for range 20 {
		mixer.StepAcoustics(20 * time.Millisecond)
	}
	if !(pb.Pan() > 0.3 && pb.AcousticState().ViaPortal) {
		t.Fatalf("open portal did not shift pan right: pan=%v state=%+v", pb.Pan(), pb.AcousticState())
	}

	buf := make([]float32, 256*2)
	if n := out.render(buf); n != 256 {
		t.Fatalf("render frames = %d, want 256", n)
	}
}
