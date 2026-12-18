package worldsync

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

type benchPos3 struct {
	X, Y, Z float32
}

type benchQuat struct {
	X, Y, Z, W float32
}

type benchAim struct {
	Yaw, Pitch float32
}

type benchHealth struct {
	HP  int `json:"hp"`
	Max int `json:"max"`
}

type benchTeam struct {
	ID uint8 `json:"id"`
}

func benchLayouts() *netplay.LayoutDocument {
	lo, hi := -1000.0, 1000.0
	angLo, angHi := -math.Pi, math.Pi
	qLo, qHi := -1.0, 1.0
	return &netplay.LayoutDocument{
		Version: 1,
		Layouts: []netplay.EntityLayout{
			{
				Name: "unit",
				Kind: 1,
				Fields: []netplay.LayoutField{
					{
						Name:        "pos",
						Type:        "vec3",
						Sync:        Always,
						Interpolate: InterpolateLinear,
						Quant:       &netplay.LayoutQuantization{Min: &lo, Max: &hi, Bits: 16},
					},
					{
						Name:        "rot",
						Type:        "quat",
						Sync:        Always,
						Interpolate: InterpolateSlerp,
						Quant:       &netplay.LayoutQuantization{Min: &qLo, Max: &qHi, Bits: 16},
					},
					{
						Name:        "aim",
						Type:        "vec2",
						Sync:        Always,
						Interpolate: InterpolateAngle,
						Quant:       &netplay.LayoutQuantization{Min: &angLo, Max: &angHi, Bits: 12},
					},
				},
			},
		},
	}
}

func setupWorldSyncBench(b *testing.B, count int) (
	*netplay.LoopbackHub,
	*entities.World,
	*entities.World,
	*WorldReplicator,
	*WorldMirror,
	[]entities.Entity,
) {
	b.Helper()
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTx := hub.AddPeer(1)
	cliTx := hub.AddPeer(2)

	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	for _, w := range []*entities.World{srvWorld, cliWorld} {
		if err := entities.RegisterCodec[benchHealth](w, "health"); err != nil {
			b.Fatal(err)
		}
		if err := entities.RegisterCodec[benchTeam](w, "team"); err != nil {
			b.Fatal(err)
		}
	}

	makePrefab := func() *entities.Prefab {
		p := entities.NewPrefab("unit")
		entities.With(p, benchPos3{X: 1, Y: 2, Z: 3})
		entities.With(p, benchQuat{X: 0, Y: 0, Z: 0, W: 1})
		entities.With(p, benchAim{Yaw: 0.1, Pitch: 0.2})
		entities.With(p, benchHealth{HP: 100, Max: 100})
		entities.With(p, benchTeam{ID: 1})
		return p
	}

	layouts := benchLayouts()
	srvNet := netplay.NewServerWorld(srvTx)
	cliNet := netplay.NewClientWorld(cliTx, 1)

	rep, err := NewWorldReplicator(srvNet, srvWorld, ReplicatorConfig{
		Prefabs: map[uint16]*entities.Prefab{1: makePrefab()},
		Layouts: layouts,
	})
	if err != nil {
		b.Fatal(err)
	}
	mirror, err := NewWorldMirror(cliNet, cliWorld, ReplicatorConfig{
		Prefabs: map[uint16]*entities.Prefab{1: makePrefab()},
		Layouts: layouts,
	})
	if err != nil {
		b.Fatal(err)
	}

	for _, target := range []SyncTarget{rep, mirror} {
		if err := Sync[benchPos3](target, Always, WithName[benchPos3]("pos"), WithInterpolation[benchPos3](InterpolateLinear)); err != nil {
			b.Fatal(err)
		}
		if err := Sync[benchQuat](target, Always, WithName[benchQuat]("rot"), WithInterpolation[benchQuat](InterpolateSlerp)); err != nil {
			b.Fatal(err)
		}
		if err := Sync[benchAim](target, Always, WithName[benchAim]("aim"), WithInterpolation[benchAim](InterpolateAngle)); err != nil {
			b.Fatal(err)
		}
		if err := Sync[benchHealth](target, OnChange); err != nil {
			b.Fatal(err)
		}
		if err := Sync[benchTeam](target, OnSpawn); err != nil {
			b.Fatal(err)
		}
	}

	ents := make([]entities.Entity, count)
	for i := range count {
		e, _, err := rep.Spawn(1, nil)
		if err != nil {
			b.Fatal(err)
		}
		ents[i] = e
	}

	// Pump initial ticks so client mirrors all entities and has buffered snapshots.
	for tick := uint32(1); tick <= 4; tick++ {
		for i, e := range ents {
			f := float32(tick) + float32(i)*0.1
			entities.Set(srvWorld, e, benchPos3{X: f, Y: f * 0.5, Z: -f})
			angle := float64(f) * 0.05
			entities.Set(srvWorld, e, benchQuat{X: 0, Y: float32(math.Sin(angle)), Z: 0, W: float32(math.Cos(angle))})
			entities.Set(srvWorld, e, benchAim{Yaw: float32(math.Sin(angle)), Pitch: float32(math.Cos(angle)) * 0.5})
		}
		if err := rep.Step(tick); err != nil {
			b.Fatal(err)
		}
		hub.Advance(time.Millisecond)
		if err := mirror.Poll(); err != nil {
			b.Fatal(err)
		}
	}
	if mirror.Count() != count {
		b.Fatalf("mirror count = %d, want %d", mirror.Count(), count)
	}
	return hub, srvWorld, cliWorld, rep, mirror, ents
}

func BenchmarkWorldReplicatorSync256(b *testing.B) {
	_, srvWorld, _, rep, mirror, ents := setupWorldSyncBench(b, 256)
	defer rep.Close()
	defer mirror.Close()

	tick := uint32(10)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tick++
		// Mutate positions/orientations/aim every tick while health stays unchanged.
		f := float32(tick%500) * 0.25
		for j, e := range ents {
			v := f + float32(j)*0.01
			entities.Set(srvWorld, e, benchPos3{X: v, Y: v * 0.5, Z: -v})
		}
		if err := rep.Sync(tick); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWorldMirrorApply256(b *testing.B) {
	_, _, _, rep, mirror, _ := setupWorldSyncBench(b, 256)
	defer rep.Close()
	defer mirror.Close()

	// Capture two distinct encoded wire payloads per entity to alternate on apply.
	type entityPair struct {
		rec *mirrorRecord
		stA netplay.EntityState
		stB netplay.EntityState
	}
	pairs := make([]entityPair, 0, len(mirror.byNet))
	for id, rec := range mirror.byNet {
		st, ok := mirror.client.Entity(id)
		if !ok {
			b.Fatal("missing client entity")
		}
		stA := st.Clone()
		// Build a second variant with slightly modified pos so components update.
		frame, err := decodeWireFrame(stA.Props)
		if err != nil {
			b.Fatal(err)
		}
		for i := range frame.components {
			if frame.components[i].name == "pos" && len(frame.components[i].data) >= 2 {
				frame.components[i].data[0] ^= 0x01
			}
		}
		stB := stA.Clone()
		stB.Props = encodeWireFrame(frame)
		pairs = append(pairs, entityPair{rec: rec, stA: stA, stB: stB})
	}

	tick := uint32(100)
	ext := int64(100)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tick++
		ext++
		useB := (i & 1) == 1
		for j := range pairs {
			st := pairs[j].stA
			if useB {
				st = pairs[j].stB
			}
			if err := mirror.applyRaw(pairs[j].rec, st, false, false, tick, ext); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkWorldMirrorInterpolate256(b *testing.B) {
	_, _, _, rep, mirror, _ := setupWorldSyncBench(b, 256)
	defer rep.Close()
	defer mirror.Close()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		alpha := float64(i%10) * 0.1
		mirror.Interpolate(2.0 + alpha)
	}
}

func BenchmarkWorldSyncStepAndPoll256(b *testing.B) {
	hub, srvWorld, _, rep, mirror, ents := setupWorldSyncBench(b, 256)
	defer rep.Close()
	defer mirror.Close()

	tick := uint32(10)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tick++
		f := float32(tick%500) * 0.25
		for j, e := range ents {
			v := f + float32(j)*0.01
			entities.Set(srvWorld, e, benchPos3{X: v, Y: v * 0.5, Z: -v})
		}
		if err := rep.Step(tick); err != nil {
			b.Fatal(err)
		}
		hub.Advance(time.Millisecond)
		if err := mirror.Poll(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLayoutCodecVec3Quant(b *testing.B) {
	lo, hi := -1000.0, 1000.0
	lc, ok := layoutCodecFromField[benchPos3](netplay.LayoutField{
		Name:  "pos",
		Type:  "vec3",
		Quant: &netplay.LayoutQuantization{Min: &lo, Max: &hi, Bits: 16},
	})
	if !ok {
		b.Fatal("expected vec3 layout codec")
	}
	v := benchPos3{X: 12.5, Y: -34.25, Z: 99.75}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		data, err := lc.Encode(v)
		if err != nil {
			b.Fatal(err)
		}
		v, err = lc.Decode(data)
		if err != nil {
			b.Fatal(err)
		}
	}
}
