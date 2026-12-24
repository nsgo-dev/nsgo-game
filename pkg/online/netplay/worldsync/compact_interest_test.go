package worldsync_test

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/worldsync"
)

type compactPos3 struct {
	X, Y, Z float32
}

type compactPos3F64 struct {
	X, Y, Z float64
}

type compactQuat struct {
	X, Y, Z, W float32
}

type compactQuatF64 struct {
	X, Y, Z, W float64
}

type compactAim struct {
	Yaw, Pitch float32
}

type compactHealth struct {
	HP int `json:"hp"`
}

func TestBitPackedMultiScalarAndSmallestThreeQuatLayoutCodecs(t *testing.T) {
	posLo, posHi := -500.0, 500.0
	angLo, angHi := -math.Pi, math.Pi
	layouts := &netplay.LayoutDocument{
		Version: 1,
		Layouts: []netplay.EntityLayout{
			{
				Kind: 1,
				Name: "actor3d",
				Fields: []netplay.LayoutField{
					{
						Name:  "pos10",
						Type:  "vec3",
						Quant: &netplay.LayoutQuantization{Min: &posLo, Max: &posHi, Bits: 10}, // 30 bits = 4 bytes (was 6)
					},
					{
						Name:  "pos12",
						Type:  "vec3",
						Quant: &netplay.LayoutQuantization{Min: &posLo, Max: &posHi, Bits: 12}, // 36 bits = 5 bytes (was 6)
					},
					{
						Name:  "aim12",
						Type:  "vec2",
						Quant: &netplay.LayoutQuantization{Min: &angLo, Max: &angHi, Bits: 12}, // 24 bits = 3 bytes (was 4)
					},
					{
						Name:  "rot10",
						Type:  "quat",
						Quant: &netplay.LayoutQuantization{Bits: 10}, // 2+30 = 32 bits = 4 bytes (was 8-16)
					},
					{
						Name: "rotDefault",
						Type: "quat", // default 12-bit smallest-three: 2+36 = 38 bits = 5 bytes (was 16)
					},
				},
			},
		},
	}

	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvNet := netplay.NewServerWorld(hub.AddPeer(1))
	cliNet := netplay.NewClientWorld(hub.AddPeer(2), 1)
	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()

	makePrefab := func() *entities.Prefab {
		p := entities.NewPrefab("actor3d")
		entities.With(p, compactPos3{X: 125.5, Y: -42.25, Z: 310.75})
		entities.With(p, compactPos3F64{X: -200.5, Y: 88.25, Z: 412.5})
		entities.With(p, compactAim{Yaw: 1.25, Pitch: -0.75})
		entities.With(p, compactQuat{X: 0.15, Y: -0.75, Z: 0.35, W: 0.5408327})
		entities.With(p, compactQuatF64{X: 0.5, Y: -0.5, Z: 0.5, W: 0.5})
		return p
	}

	rep, err := worldsync.NewWorldReplicator(srvNet, srvWorld, worldsync.ReplicatorConfig{
		Prefabs:     map[uint16]*entities.Prefab{1: makePrefab()},
		Layouts:     layouts,
		WireVersion: worldsync.WireFormatV2,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rep.Close()

	mirror, err := worldsync.NewWorldMirror(cliNet, cliWorld, worldsync.ReplicatorConfig{
		Prefabs:     map[uint16]*entities.Prefab{1: makePrefab()},
		Layouts:     layouts,
		WireVersion: worldsync.WireFormatV2,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer mirror.Close()

	for _, target := range []worldsync.SyncTarget{rep, mirror} {
		if err := worldsync.Sync[compactPos3](target, worldsync.Always, worldsync.WithName[compactPos3]("pos10")); err != nil {
			t.Fatal(err)
		}
		if err := worldsync.Sync[compactPos3F64](target, worldsync.Always, worldsync.WithName[compactPos3F64]("pos12")); err != nil {
			t.Fatal(err)
		}
		if err := worldsync.Sync[compactAim](target, worldsync.Always, worldsync.WithName[compactAim]("aim12")); err != nil {
			t.Fatal(err)
		}
		if err := worldsync.Sync[compactQuat](target, worldsync.Always, worldsync.WithName[compactQuat]("rot10")); err != nil {
			t.Fatal(err)
		}
		if err := worldsync.Sync[compactQuatF64](target, worldsync.Always, worldsync.WithName[compactQuatF64]("rotDefault")); err != nil {
			t.Fatal(err)
		}
	}

	_, netID, err := rep.Spawn(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := rep.Step(1); err != nil {
		t.Fatal(err)
	}
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}

	// Verify total Props payload reflects bit-packed + smallest-three + ordinal compression:
	// Header(11) + count(1) + 5*(flags 1 + ordinal 1 + len 1) + payloads(4 + 5 + 3 + 4 + 5 = 21) = 48 bytes total!
	st, _ := srvNet.Entity(netID)
	if len(st.Props) != 48 {
		t.Fatalf("compact v2 Props length = %d bytes, want exact 48 bytes", len(st.Props))
	}

	cliE, ok := mirror.Entity(netID)
	if !ok {
		t.Fatal("mirrored entity missing")
	}
	gotPos10, _ := entities.Get[compactPos3](cliWorld, cliE)
	pos10Tol := float64(posHi-posLo) / float64((1<<10)-1)
	if !(math.Abs(float64(gotPos10.X)-125.5) <= pos10Tol) ||
		!(math.Abs(float64(gotPos10.Y)-(-42.25)) <= pos10Tol) ||
		!(math.Abs(float64(gotPos10.Z)-310.75) <= pos10Tol) {
		t.Fatalf("pos10 round-trip = %+v, exceeds tol %v", gotPos10, pos10Tol)
	}

	gotPos12, _ := entities.Get[compactPos3F64](cliWorld, cliE)
	pos12Tol := float64(posHi-posLo) / float64((1<<12)-1)
	if !(math.Abs(gotPos12.X-(-200.5)) <= pos12Tol) ||
		!(math.Abs(gotPos12.Y-88.25) <= pos12Tol) ||
		!(math.Abs(gotPos12.Z-412.5) <= pos12Tol) {
		t.Fatalf("pos12 round-trip = %+v, exceeds tol %v", gotPos12, pos12Tol)
	}

	gotAim, _ := entities.Get[compactAim](cliWorld, cliE)
	aimTol := (angHi - angLo) / float64((1<<12)-1)
	if !(math.Abs(float64(gotAim.Yaw)-1.25) <= aimTol) || !(math.Abs(float64(gotAim.Pitch)-(-0.75)) <= aimTol) {
		t.Fatalf("aim12 round-trip = %+v, exceeds tol %v", gotAim, aimTol)
	}

	gotRot10, _ := entities.Get[compactQuat](cliWorld, cliE)
	dot10 := math.Abs(float64(gotRot10.X)*0.15 + float64(gotRot10.Y)*(-0.75) + float64(gotRot10.Z)*0.35 + float64(gotRot10.W)*0.5408327)
	if dot10 > 1 {
		dot10 = 1
	}
	if angErr := 2 * math.Acos(dot10); !(angErr <= 0.005) {
		t.Fatalf("rot10 angular error = %v rad, want < 0.005 rad (got %+v)", angErr, gotRot10)
	}

	gotRot12, _ := entities.Get[compactQuatF64](cliWorld, cliE)
	dot12 := math.Abs(gotRot12.X*0.5 + gotRot12.Y*(-0.5) + gotRot12.Z*0.5 + gotRot12.W*0.5)
	if dot12 > 1 {
		dot12 = 1
	}
	if angErr := 2 * math.Acos(dot12); !(angErr <= 0.0015) {
		t.Fatalf("rotDefault(12-bit) angular error = %v rad, want < 0.0015 rad (got %+v)", angErr, gotRot12)
	}
}

func TestWireFormatV2OrdinalsCutBytesAndRejectSchemaMismatch(t *testing.T) {
	posLo, posHi := -1000.0, 1000.0
	layouts := &netplay.LayoutDocument{
		Version: 1,
		Layouts: []netplay.EntityLayout{
			{
				Kind: 1,
				Name: "character",
				Fields: []netplay.LayoutField{
					{Name: "character_transform_3d", Type: "vec3", Quant: &netplay.LayoutQuantization{Min: &posLo, Max: &posHi, Bits: 16}},
					{Name: "character_orientation_quat", Type: "quat", Quant: &netplay.LayoutQuantization{Bits: 10}},
					{Name: "character_aim_angles", Type: "vec2", Quant: &netplay.LayoutQuantization{Min: &posLo, Max: &posHi, Bits: 12}, Owner: netplay.OwnerClient},
				},
			},
		},
	}

	runVersion := func(ver uint8) (propsBytes int) {
		hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
		srvNet := netplay.NewServerWorld(hub.AddPeer(1))
		cliNet := netplay.NewClientWorld(hub.AddPeer(2), 1)
		srvWorld := entities.NewWorld()
		cliWorld := entities.NewWorld()
		_ = entities.RegisterCodec[compactHealth](srvWorld, "character_health_state")
		_ = entities.RegisterCodec[compactHealth](cliWorld, "character_health_state")

		makePrefab := func() *entities.Prefab {
			p := entities.NewPrefab("character")
			entities.With(p, compactPos3{X: 10, Y: 20, Z: 30})
			entities.With(p, compactQuat{X: 0, Y: 0, Z: 0, W: 1})
			entities.With(p, compactAim{Yaw: 1, Pitch: 2})
			entities.With(p, compactHealth{HP: 100})
			return p
		}

		rep, err := worldsync.NewWorldReplicator(srvNet, srvWorld, worldsync.ReplicatorConfig{
			Prefabs:     map[uint16]*entities.Prefab{1: makePrefab()},
			Layouts:     layouts,
			WireVersion: ver,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer rep.Close()
		mirror, err := worldsync.NewWorldMirror(cliNet, cliWorld, worldsync.ReplicatorConfig{
			Prefabs:     map[uint16]*entities.Prefab{1: makePrefab()},
			Layouts:     layouts,
			WireVersion: ver,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer mirror.Close()

		for _, target := range []worldsync.SyncTarget{rep, mirror} {
			if err := worldsync.Sync[compactPos3](target, worldsync.Always, worldsync.WithName[compactPos3]("character_transform_3d")); err != nil {
				t.Fatal(err)
			}
			if err := worldsync.Sync[compactQuat](target, worldsync.Always, worldsync.WithName[compactQuat]("character_orientation_quat")); err != nil {
				t.Fatal(err)
			}
			if err := worldsync.Sync[compactAim](target, worldsync.Always, worldsync.WithName[compactAim]("character_aim_angles")); err != nil {
				t.Fatal(err)
			}
			if err := worldsync.Sync[compactHealth](target, worldsync.OnChange); err != nil {
				t.Fatal(err)
			}
		}

		if rep.SchemaHash() != mirror.SchemaHash() {
			t.Fatalf("SchemaHash mismatch: rep=%x mirror=%x", rep.SchemaHash(), mirror.SchemaHash())
		}

		_, netID, err := rep.Spawn(1, nil, worldsync.WithOwnerPeer(2))
		if err != nil {
			t.Fatal(err)
		}
		if err := rep.Step(1); err != nil {
			t.Fatal(err)
		}
		if err := mirror.Poll(); err != nil {
			t.Fatal(err)
		}
		st, _ := srvNet.Entity(netID)
		propsBytes = len(st.Props)

		// Exercise client-owned PublishEntity under the selected wire version.
		cliE, _ := mirror.Entity(netID)
		entities.Set(cliWorld, cliE, compactAim{Yaw: 42, Pitch: -15})
		if err := mirror.PublishEntity(netID); err != nil {
			t.Fatalf("ver=%d PublishEntity: %v", ver, err)
		}
		if err := rep.Step(2); err != nil {
			t.Fatal(err)
		}
		srvE, _ := rep.Entity(netID)
		gotAim, _ := entities.Get[compactAim](srvWorld, srvE)
		if !(math.Abs(float64(gotAim.Yaw)-42) <= 1.0) || !(math.Abs(float64(gotAim.Pitch)-(-15)) <= 1.0) {
			t.Fatalf("ver=%d server aim after PublishEntity = %+v, want ~(42, -15)", ver, gotAim)
		}
		return propsBytes
	}

	v1Bytes := runVersion(worldsync.WireFormatV1)
	v2Bytes := runVersion(worldsync.WireFormatV2)
	// Four component names total 90 UTF-8 bytes vs 4 single-byte ordinals -> v2 must save > 80 bytes per entity!
	if v1Bytes-v2Bytes < 80 {
		t.Fatalf("expected WireFormatV2 to save >= 80 bytes/entity vs v1, got v1=%d v2=%d", v1Bytes, v2Bytes)
	}

	// Verify v2 rejects a client with a different registered component set (schema hash mismatch).
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvNet := netplay.NewServerWorld(hub.AddPeer(1))
	cliNet := netplay.NewClientWorld(hub.AddPeer(2), 1)
	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	_ = entities.RegisterCodec[compactHealth](srvWorld, "health")
	_ = entities.RegisterCodec[compactHealth](cliWorld, "health")
	makeP := func() *entities.Prefab {
		p := entities.NewPrefab("unit")
		entities.With(p, compactHealth{HP: 50})
		entities.With(p, compactPos3{X: 1, Y: 2, Z: 3})
		return p
	}
	rep, _ := worldsync.NewWorldReplicator(srvNet, srvWorld, worldsync.ReplicatorConfig{
		Prefabs:     map[uint16]*entities.Prefab{1: makeP()},
		Layouts:     layouts,
		WireVersion: worldsync.WireFormatV2,
	})
	defer rep.Close()
	_ = worldsync.Sync[compactHealth](rep, worldsync.OnChange)
	_ = worldsync.Sync[compactPos3](rep, worldsync.Always, worldsync.WithName[compactPos3]("character_transform_3d"))

	// Mirror omits compactPos3 -> different component ordinal table -> SchemaHash differs!
	mirror, _ := worldsync.NewWorldMirror(cliNet, cliWorld, worldsync.ReplicatorConfig{
		Prefabs:     map[uint16]*entities.Prefab{1: makeP()},
		Layouts:     layouts,
		WireVersion: worldsync.WireFormatV2,
	})
	defer mirror.Close()
	_ = worldsync.Sync[compactHealth](mirror, worldsync.OnChange)

	_, _, _ = rep.Spawn(1, nil)
	_ = rep.Step(1)
	if err := mirror.Poll(); !errors.Is(err, worldsync.ErrPrefabTableMismatch) {
		t.Fatalf("v2 mismatched component table err = %v, want ErrPrefabTableMismatch", err)
	}

	// Unsupported WireVersion rejected at construction.
	if _, err := worldsync.NewWorldReplicator(srvNet, srvWorld, worldsync.ReplicatorConfig{
		Prefabs:     map[uint16]*entities.Prefab{1: makeP()},
		WireVersion: 99,
	}); !errors.Is(err, worldsync.ErrInvalidConfig) {
		t.Fatalf("WireVersion=99 err = %v, want ErrInvalidConfig", err)
	}
}

func TestWorldReplicatorTransformExtractorWithGridInterest2DAnd3D(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvNet := netplay.NewServerWorld(hub.AddPeer(1))
	cliNet := netplay.NewClientWorld(hub.AddPeer(2), 1)
	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()

	for _, w := range []*entities.World{srvWorld, cliWorld} {
		_ = entities.RegisterCodec[compactPos3](w, "pos3")
		_ = entities.RegisterCodec[compactHealth](w, "hp")
	}

	makePrefab := func() *entities.Prefab {
		p := entities.NewPrefab("ship")
		entities.With(p, compactPos3{})
		entities.With(p, compactHealth{HP: 100})
		return p
	}

	rep, err := worldsync.NewWorldReplicator(srvNet, srvWorld, worldsync.ReplicatorConfig{
		Prefabs: map[uint16]*entities.Prefab{1: makePrefab()},
		TransformExtractor: func(w *entities.World, e entities.Entity) (float32, float32, float32, bool) {
			p, ok := entities.Get[compactPos3](w, e)
			if !ok {
				return 0, 0, 0, false
			}
			return p.X, p.Y, p.Z, true
		},
		WireVersion: worldsync.WireFormatV2,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rep.Close()
	mirror, err := worldsync.NewWorldMirror(cliNet, cliWorld, worldsync.ReplicatorConfig{
		Prefabs:     map[uint16]*entities.Prefab{1: makePrefab()},
		WireVersion: worldsync.WireFormatV2,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer mirror.Close()

	for _, target := range []worldsync.SyncTarget{rep, mirror} {
		_ = worldsync.Sync[compactPos3](target, worldsync.Always)
		_ = worldsync.Sync[compactHealth](target, worldsync.OnChange)
	}

	grid3D := &netplay.GridInterest3D{
		CellSize:      50,
		MaxDistance:   120,
		ConeHalfAngle: float32(math.Pi / 3), // 60 deg half-angle (120 deg FOV)
		CloseRadius:   15,
		Position:      rep.Position3D,
		Focus: func(peer netplay.PeerID) (netplay.PeerView3D, bool) {
			return netplay.PeerView3D{X: 0, Y: 0, Z: 0, DirX: 0, DirY: 0, DirZ: 1}, true
		},
	}
	srvNet.SetInterestProvider(grid3D)
	srvNet.SetPriorityFunc(grid3D.Priority)

	aheadE, aheadID, _ := rep.Spawn(1, nil, worldsync.WithSetup(func(w *entities.World, e entities.Entity) {
		entities.Set(w, e, compactPos3{X: 10, Y: 5, Z: 70})
	}))
	behindFarE, behindFarID, _ := rep.Spawn(1, nil, worldsync.WithSetup(func(w *entities.World, e entities.Entity) {
		entities.Set(w, e, compactPos3{X: 0, Y: 0, Z: -60})
	}))
	_, behindCloseID, _ := rep.Spawn(1, nil, worldsync.WithSetup(func(w *entities.World, e entities.Entity) {
		entities.Set(w, e, compactPos3{X: 0, Y: 0, Z: -10})
	}))

	// Verify 2D EntityState.X/Y was also populated automatically on Spawn.
	if st, ok := srvNet.Entity(aheadID); !ok || st.X != 10 || st.Y != 5 {
		t.Fatalf("ahead EntityState X/Y = (%v,%v), want (10,5)", st.X, st.Y)
	}

	if err := rep.Step(1); err != nil {
		t.Fatal(err)
	}
	hub.Advance(time.Millisecond)
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}

	if _, ok := mirror.Entity(aheadID); !ok {
		t.Fatal("ahead entity missing from 3D GridInterest3D mirror")
	}
	if _, ok := mirror.Entity(behindCloseID); !ok {
		t.Fatal("behind-close entity missing from CloseRadius mirror")
	}
	if _, ok := mirror.Entity(behindFarID); ok {
		t.Fatal("behind-far entity leaked outside view cone")
	}

	// Move behindFarE into the forward view cone and move aheadE beyond MaxDistance.
	entities.Set(srvWorld, behindFarE, compactPos3{X: 0, Y: 0, Z: 50})
	entities.Set(srvWorld, aheadE, compactPos3{X: 0, Y: 0, Z: 250})
	if err := rep.Step(2); err != nil {
		t.Fatal(err)
	}
	hub.Advance(time.Millisecond)
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}

	if _, ok := mirror.Entity(behindFarID); !ok {
		t.Fatal("behindFar entity did not spawn after moving into 3D view cone")
	}
	if _, ok := mirror.Entity(aheadID); ok {
		t.Fatal("ahead entity did not despawn after leaving MaxDistance")
	}

	// Verify 2D GridInterest also filters worldsync entities directly via EntityState.X/Y.
	grid2D := &netplay.GridInterest{
		CellSize: 50,
		Radius:   1,
		Focus:    func(netplay.PeerID) (float32, float32, bool) { return 0, 0, true },
	}
	srvNet.SetInterestProvider(grid2D)
	entities.Set(srvWorld, aheadE, compactPos3{X: 500, Y: 500, Z: 0})
	entities.Set(srvWorld, behindFarE, compactPos3{X: 15, Y: 15, Z: 0})
	if err := rep.Step(3); err != nil {
		t.Fatal(err)
	}
	hub.Advance(time.Millisecond)
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}
	if _, ok := mirror.Entity(behindFarID); !ok {
		t.Fatal("near 2D entity missing under 2D GridInterest")
	}
	if _, ok := mirror.Entity(aheadID); ok {
		t.Fatal("far 2D entity leaked under 2D GridInterest")
	}
}

func TestWorldReplicatorDormancySkipsEncodingAndFlushes(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvNet := netplay.NewServerWorld(hub.AddPeer(1))
	cliNet := netplay.NewClientWorld(hub.AddPeer(2), 1)
	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()

	makePrefab := func() *entities.Prefab {
		p := entities.NewPrefab("crate")
		entities.With(p, compactHealth{HP: 100})
		return p
	}

	encodeCalls := 0
	codec := worldsync.LayoutCodec[compactHealth]{
		Encode: func(h compactHealth) ([]byte, error) {
			encodeCalls++
			return []byte{byte(h.HP)}, nil
		},
		Decode: func(b []byte) (compactHealth, error) {
			return compactHealth{HP: int(b[0])}, nil
		},
	}

	rep, _ := worldsync.NewWorldReplicator(srvNet, srvWorld, worldsync.ReplicatorConfig{
		Prefabs:     map[uint16]*entities.Prefab{1: makePrefab()},
		WireVersion: worldsync.WireFormatV2,
	})
	defer rep.Close()
	mirror, _ := worldsync.NewWorldMirror(cliNet, cliWorld, worldsync.ReplicatorConfig{
		Prefabs:     map[uint16]*entities.Prefab{1: makePrefab()},
		WireVersion: worldsync.WireFormatV2,
	})
	defer mirror.Close()
	_ = worldsync.Sync[compactHealth](rep, worldsync.Always, worldsync.WithName[compactHealth]("hp"), worldsync.WithCodec(codec))
	_ = worldsync.Sync[compactHealth](mirror, worldsync.Always, worldsync.WithName[compactHealth]("hp"), worldsync.WithCodec(codec))

	e, id, _ := rep.Spawn(1, nil)
	_ = rep.Step(1)
	_ = mirror.Poll()

	if !rep.SetDormant(id, true) {
		t.Fatal("rep.SetDormant(id, true) returned false")
	}
	beforeDormantCalls := encodeCalls
	for tick := uint32(2); tick <= 10; tick++ {
		entities.Set(srvWorld, e, compactHealth{HP: int(tick)})
		if err := rep.Step(tick); err != nil {
			t.Fatal(err)
		}
		_ = mirror.Poll()
	}
	if encodeCalls != beforeDormantCalls {
		t.Fatalf("dormant entity invoked Encode %d times across 9 ticks, want 0", encodeCalls-beforeDormantCalls)
	}
	cliE, _ := mirror.Entity(id)
	if hp, _ := entities.Get[compactHealth](cliWorld, cliE); hp.HP != 100 {
		t.Fatalf("client HP changed while dormant: got %d, want 100", hp.HP)
	}

	// FlushDormancy encodes and replicates once, then returns to DormancyDormant.
	if !rep.FlushDormancy(id) {
		t.Fatal("FlushDormancy failed")
	}
	if err := rep.Step(11); err != nil {
		t.Fatal(err)
	}
	_ = mirror.Poll()
	if hp, _ := entities.Get[compactHealth](cliWorld, cliE); hp.HP != 10 {
		t.Fatalf("client HP after FlushDormancy = %d, want 10", hp.HP)
	}
	if d, _ := rep.Dormancy(id); d != netplay.DormancyDormant {
		t.Fatalf("Dormancy after flush = %v, want dormant", d)
	}
}

func TestWorldReplicatorOwnerUpdateClearsStalePosition(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvNet := netplay.NewServerWorld(hub.AddPeer(1))
	cliNet := netplay.NewClientWorld(hub.AddPeer(2), 1)
	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()

	for _, w := range []*entities.World{srvWorld, cliWorld} {
		_ = entities.RegisterCodec[compactPos3](w, "pos3")
	}
	makePrefab := func() *entities.Prefab {
		p := entities.NewPrefab("ship")
		entities.With(p, compactPos3{X: 10, Y: 20, Z: 30})
		return p
	}

	rep, err := worldsync.NewWorldReplicator(srvNet, srvWorld, worldsync.ReplicatorConfig{
		Prefabs: map[uint16]*entities.Prefab{1: makePrefab()},
		TransformExtractor: func(w *entities.World, e entities.Entity) (float32, float32, float32, bool) {
			p, ok := entities.Get[compactPos3](w, e)
			if !ok {
				return 0, 0, 0, false
			}
			return p.X, p.Y, p.Z, true
		},
		WireVersion: worldsync.WireFormatV2,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rep.Close()

	mirror, err := worldsync.NewWorldMirror(cliNet, cliWorld, worldsync.ReplicatorConfig{
		Prefabs:     map[uint16]*entities.Prefab{1: makePrefab()},
		WireVersion: worldsync.WireFormatV2,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer mirror.Close()

	for _, target := range []worldsync.SyncTarget{rep, mirror} {
		if err := worldsync.Sync[compactPos3](target, worldsync.Always, worldsync.WithOwner[compactPos3](worldsync.OwnerClient)); err != nil {
			t.Fatal(err)
		}
	}

	_, netID, err := rep.Spawn(1, nil, worldsync.WithOwnerPeer(2))
	if err != nil {
		t.Fatal(err)
	}
	if err := rep.Step(1); err != nil {
		t.Fatal(err)
	}
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, ok := rep.EntityPosition(netID); !ok {
		t.Fatal("expected initial cached position before owner removes component")
	}

	// Owner removes compactPos3 and publishes: handleOwnerUpdate must clear stale cached position.
	cliE, _ := mirror.Entity(netID)
	entities.Remove[compactPos3](cliWorld, cliE)
	if err := mirror.PublishEntity(netID); err != nil {
		t.Fatal(err)
	}
	if err := rep.Step(2); err != nil {
		t.Fatal(err)
	}
	if _, _, _, ok := rep.EntityPosition(netID); ok {
		t.Fatal("stale position remained cached after owner update removed TransformExtractor source component")
	}
}
