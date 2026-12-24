package worldsync_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/worldsync"
)

type Health struct {
	HP  int `json:"hp"`
	Max int `json:"max"`
}

type Transform3D struct {
	X float32 `json:"x"`
	Y float32 `json:"y"`
	Z float32 `json:"z"`
}

type Aim struct {
	Yaw   float32 `json:"yaw"`
	Pitch float32 `json:"pitch"`
}

type Team struct {
	ID uint8 `json:"id"`
}

type LocalVFX struct {
	ParticleTag string
	FlashTimer  float32
}

type StatusTag struct {
	Shielded bool `json:"shielded"`
}

func newTestPrefabs() (map[uint16]*entities.Prefab, *entities.Prefab, *entities.Prefab) {
	soldier := entities.NewPrefab("soldier")
	entities.With(soldier, Health{HP: 100, Max: 100})
	entities.With(soldier, Transform3D{X: 1, Y: 2, Z: 3})
	entities.With(soldier, Aim{Yaw: 0, Pitch: 0})
	entities.With(soldier, Team{ID: 1})
	entities.With(soldier, LocalVFX{ParticleTag: "default-glow", FlashTimer: 1.5})

	crate := entities.NewPrefab("crate")
	entities.With(crate, Health{HP: 50, Max: 50})
	entities.With(crate, Transform3D{X: 10, Y: 0, Z: -4})
	entities.With(crate, LocalVFX{ParticleTag: "wood-dust"})

	return map[uint16]*entities.Prefab{
		1: soldier,
		2: crate,
	}, soldier, crate
}

func registerTestCodecs(t *testing.T, w *entities.World) {
	t.Helper()
	for _, err := range []error{
		entities.RegisterCodec[Health](w, "health"),
		entities.RegisterCodec[Transform3D](w, "transform"),
		entities.RegisterCodec[Aim](w, "aim"),
		entities.RegisterCodec[Team](w, "team"),
		entities.RegisterCodec[StatusTag](w, "status"),
	} {
		if err != nil {
			t.Fatalf("RegisterCodec: %v", err)
		}
	}
}

func registerDefaultSyncedComponents(t *testing.T, target worldsync.SyncTarget) {
	t.Helper()
	if err := worldsync.Sync[Health](target, worldsync.OnChange); err != nil {
		t.Fatalf("Sync[Health]: %v", err)
	}
	if err := worldsync.Sync[Transform3D](target, worldsync.Always, worldsync.Interpolate[Transform3D]()); err != nil {
		t.Fatalf("Sync[Transform3D]: %v", err)
	}
	if err := worldsync.Sync[Team](target, worldsync.OnSpawn); err != nil {
		t.Fatalf("Sync[Team]: %v", err)
	}
	if err := worldsync.Sync[StatusTag](target, worldsync.OnChange); err != nil {
		t.Fatalf("Sync[StatusTag]: %v", err)
	}
}

func pump(hub *netplay.LoopbackHub) {
	hub.Advance(time.Millisecond)
}

func TestLoopbackSpawnUpdateDespawnAndLocalComponents(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTx := hub.AddPeer(1)
	cliTx := hub.AddPeer(2)

	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	registerTestCodecs(t, srvWorld)
	registerTestCodecs(t, cliWorld)

	srvPrefabs, _, _ := newTestPrefabs()
	cliPrefabs, _, _ := newTestPrefabs()

	var receivedSpawnData []byte
	var receivedSpawnKind uint16

	srvNet := netplay.NewServerWorld(srvTx)
	cliNet := netplay.NewClientWorld(cliTx, 1)

	rep, err := worldsync.NewWorldReplicator(srvNet, srvWorld, worldsync.ReplicatorConfig{Prefabs: srvPrefabs})
	if err != nil {
		t.Fatalf("NewWorldReplicator: %v", err)
	}
	defer rep.Close()

	mirror, err := worldsync.NewWorldMirror(cliNet, cliWorld, worldsync.ReplicatorConfig{
		Prefabs: cliPrefabs,
		OnSpawnData: func(kind uint16, e entities.Entity, id netplay.EntityID, data []byte) error {
			receivedSpawnKind = kind
			receivedSpawnData = bytes.Clone(data)
			// Mutate a local non-synced component on spawn to verify replication never overwrites it.
			entities.Set(cliWorld, e, LocalVFX{ParticleTag: "client-local-vfx", FlashTimer: 9.0})
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewWorldMirror: %v", err)
	}
	defer mirror.Close()

	registerDefaultSyncedComponents(t, rep)
	registerDefaultSyncedComponents(t, mirror)

	// Spawn soldier with custom spawnData and initial component override.
	srvSoldier, netID, err := rep.Spawn(1, []byte("squad-alpha"), worldsync.WithSetup(func(w *entities.World, e entities.Entity) {
		entities.Set(w, e, Team{ID: 7})
		entities.Set(w, e, StatusTag{Shielded: true})
		entities.Set(w, e, LocalVFX{ParticleTag: "server-only-tag", FlashTimer: 42})
	}))
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if gotID, ok := rep.NetID(srvSoldier); !ok || gotID != netID {
		t.Fatalf("rep.NetID = (%d, %v), want (%d, true)", gotID, ok, netID)
	}
	if gotE, ok := rep.Entity(netID); !ok || gotE != srvSoldier {
		t.Fatalf("rep.Entity = (%v, %v), want (%v, true)", gotE, ok, srvSoldier)
	}

	if err := rep.Step(1); err != nil {
		t.Fatalf("rep.Step(1): %v", err)
	}
	pump(hub)
	if err := mirror.Poll(); err != nil {
		t.Fatalf("mirror.Poll(1): %v", err)
	}

	cliSoldier, ok := mirror.Entity(netID)
	if !ok || !cliWorld.Alive(cliSoldier) {
		t.Fatalf("client did not spawn entity for netID %d", netID)
	}
	if gotNetID, ok := mirror.NetID(cliSoldier); !ok || gotNetID != netID {
		t.Fatalf("mirror.NetID = (%d, %v), want (%d, true)", gotNetID, ok, netID)
	}
	if kind, ok := mirror.Kind(netID); !ok || kind != 1 {
		t.Fatalf("mirror.Kind = (%d, %v), want (1, true)", kind, ok)
	}
	if receivedSpawnKind != 1 || string(receivedSpawnData) != "squad-alpha" {
		t.Fatalf("OnSpawnData got (%d, %q), want (1, %q)", receivedSpawnKind, receivedSpawnData, "squad-alpha")
	}

	// Verify initial synced components.
	if hp, ok := entities.Get[Health](cliWorld, cliSoldier); !ok || hp.HP != 100 {
		t.Fatalf("client Health = (%+v, %v), want HP=100", hp, ok)
	}
	if team, ok := entities.Get[Team](cliWorld, cliSoldier); !ok || team.ID != 7 {
		t.Fatalf("client Team = (%+v, %v), want ID=7", team, ok)
	}
	if st, ok := entities.Get[StatusTag](cliWorld, cliSoldier); !ok || !st.Shielded {
		t.Fatalf("client StatusTag = (%+v, %v), want Shielded=true", st, ok)
	}

	// Update Health (OnChange), Transform3D (Always), Team (OnSpawn -> must NOT re-sync),
	// remove StatusTag, and mutate server's non-synced LocalVFX.
	entities.Set(srvWorld, srvSoldier, Health{HP: 65, Max: 100})
	entities.Set(srvWorld, srvSoldier, Transform3D{X: 11, Y: 22, Z: 33})
	entities.Set(srvWorld, srvSoldier, Team{ID: 99})
	entities.Remove[StatusTag](srvWorld, srvSoldier)
	entities.Set(srvWorld, srvSoldier, LocalVFX{ParticleTag: "mutated-server-only"})

	if err := rep.Step(2); err != nil {
		t.Fatalf("rep.Step(2): %v", err)
	}
	pump(hub)
	if err := mirror.Poll(); err != nil {
		t.Fatalf("mirror.Poll(2): %v", err)
	}

	if hp, _ := entities.Get[Health](cliWorld, cliSoldier); hp.HP != 65 {
		t.Fatalf("client Health after update = %+v, want HP=65", hp)
	}
	if tr, _ := entities.Get[Transform3D](cliWorld, cliSoldier); tr.X != 11 || tr.Y != 22 || tr.Z != 33 {
		t.Fatalf("client Transform3D after update = %+v, want {11 22 33}", tr)
	}
	// OnSpawn component must NOT overwrite client with later server mutation.
	if team, _ := entities.Get[Team](cliWorld, cliSoldier); team.ID != 7 {
		t.Fatalf("client Team = %+v, want 7 (OnSpawn must not re-sync)", team)
	}
	// Removed synced component must be detached on client.
	if entities.Has[StatusTag](cliWorld, cliSoldier) {
		t.Fatal("client StatusTag should have been removed after server removal")
	}
	// Non-synced local component must remain untouched on client.
	if vfx, ok := entities.Get[LocalVFX](cliWorld, cliSoldier); !ok || vfx.ParticleTag != "client-local-vfx" || vfx.FlashTimer != 9.0 {
		t.Fatalf("client LocalVFX overwritten: got (%+v, %v)", vfx, ok)
	}

	// Direct world.Destroy on server should also despawn cleanly on client!
	srvWorld.Destroy(srvSoldier)
	if rep.Count() != 0 {
		t.Fatalf("rep.Count after world.Destroy = %d, want 0", rep.Count())
	}
	if err := rep.Step(3); err != nil {
		t.Fatalf("rep.Step(3): %v", err)
	}
	pump(hub)
	if err := mirror.Poll(); err != nil {
		t.Fatalf("mirror.Poll(3): %v", err)
	}
	if cliWorld.Alive(cliSoldier) {
		t.Fatal("client entity still alive after server despawn")
	}
	if mirror.Count() != 0 {
		t.Fatalf("mirror.Count after despawn = %d, want 0", mirror.Count())
	}
}

func TestLateJoinReceivesAllLiveEntitiesAndSpawnData(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTx := hub.AddPeer(1)
	earlyTx := hub.AddPeer(2)

	srvWorld := entities.NewWorld()
	earlyWorld := entities.NewWorld()
	registerTestCodecs(t, srvWorld)
	registerTestCodecs(t, earlyWorld)

	srvPrefabs, _, _ := newTestPrefabs()
	earlyPrefabs, _, _ := newTestPrefabs()

	rep, err := worldsync.NewWorldReplicator(netplay.NewServerWorld(srvTx), srvWorld, worldsync.ReplicatorConfig{Prefabs: srvPrefabs})
	if err != nil {
		t.Fatal(err)
	}
	defer rep.Close()
	registerDefaultSyncedComponents(t, rep)

	earlyMirror, err := worldsync.NewWorldMirror(netplay.NewClientWorld(earlyTx, 1), earlyWorld, worldsync.ReplicatorConfig{Prefabs: earlyPrefabs})
	if err != nil {
		t.Fatal(err)
	}
	defer earlyMirror.Close()
	registerDefaultSyncedComponents(t, earlyMirror)

	e1, id1, err := rep.Spawn(1, []byte("alpha"))
	if err != nil {
		t.Fatal(err)
	}
	e2, id2, err := rep.Spawn(2, []byte("ammo-crate"))
	if err != nil {
		t.Fatal(err)
	}
	eTemp, _, err := rep.Spawn(2, []byte("temp-crate"))
	if err != nil {
		t.Fatal(err)
	}

	_ = rep.Step(1)
	pump(hub)
	_ = earlyMirror.Poll()

	// Mutate live entities and despawn temp crate before late joiner connects.
	entities.Set(srvWorld, e1, Health{HP: 42, Max: 100})
	entities.Set(srvWorld, e2, Transform3D{X: 99, Y: 5, Z: -2})
	rep.Despawn(eTemp)

	_ = rep.Step(2)
	pump(hub)
	_ = earlyMirror.Poll()

	// Late joiner connects at tick 3.
	lateTx := hub.AddPeer(3)
	lateWorld := entities.NewWorld()
	registerTestCodecs(t, lateWorld)
	latePrefabs, _, _ := newTestPrefabs()
	spawnPayloads := make(map[netplay.EntityID]string)

	lateMirror, err := worldsync.NewWorldMirror(netplay.NewClientWorld(lateTx, 1), lateWorld, worldsync.ReplicatorConfig{
		Prefabs: latePrefabs,
		OnSpawnData: func(_ uint16, _ entities.Entity, id netplay.EntityID, data []byte) error {
			spawnPayloads[id] = string(data)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer lateMirror.Close()
	registerDefaultSyncedComponents(t, lateMirror)

	_ = rep.Step(3)
	pump(hub)
	if err := lateMirror.Poll(); err != nil {
		t.Fatalf("lateMirror.Poll: %v", err)
	}

	if lateMirror.Count() != 2 {
		t.Fatalf("lateMirror.Count = %d, want 2", lateMirror.Count())
	}
	le1, ok1 := lateMirror.Entity(id1)
	le2, ok2 := lateMirror.Entity(id2)
	if !ok1 || !ok2 {
		t.Fatalf("late joiner missing live entities: ok1=%v ok2=%v", ok1, ok2)
	}
	if hp, _ := entities.Get[Health](lateWorld, le1); hp.HP != 42 {
		t.Fatalf("late joiner entity 1 HP = %d, want 42", hp.HP)
	}
	if tr, _ := entities.Get[Transform3D](lateWorld, le2); tr.X != 99 || tr.Y != 5 || tr.Z != -2 {
		t.Fatalf("late joiner entity 2 Transform3D = %+v, want {99 5 -2}", tr)
	}
	if spawnPayloads[id1] != "alpha" || spawnPayloads[id2] != "ammo-crate" {
		t.Fatalf("late joiner spawnData = %v, want alpha and ammo-crate", spawnPayloads)
	}
}

func TestSpawnLimitAndUnknownKindAndPrefabMismatchReported(t *testing.T) {
	t.Run("SpawnLimit and unknown server kind", func(t *testing.T) {
		hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
		srvTx := hub.AddPeer(1)
		srvWorld := entities.NewWorld()
		prefabs, _, _ := newTestPrefabs()

		rep, err := worldsync.NewWorldReplicator(netplay.NewServerWorld(srvTx), srvWorld, worldsync.ReplicatorConfig{
			Prefabs:    prefabs,
			SpawnLimit: 2,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer rep.Close()

		if _, _, err := rep.Spawn(99, nil); !errors.Is(err, worldsync.ErrUnknownKind) {
			t.Fatalf("Spawn(99) err = %v, want ErrUnknownKind", err)
		}
		e1, _, err := rep.Spawn(1, nil)
		if err != nil {
			t.Fatalf("Spawn 1: %v", err)
		}
		if _, _, err := rep.Spawn(2, nil); err != nil {
			t.Fatalf("Spawn 2: %v", err)
		}
		if _, _, err := rep.Spawn(1, nil); !errors.Is(err, worldsync.ErrSpawnLimitReached) {
			t.Fatalf("Spawn 3 err = %v, want ErrSpawnLimitReached", err)
		}
		// Despawning frees a slot.
		rep.Despawn(e1)
		if _, _, err := rep.Spawn(1, nil); err != nil {
			t.Fatalf("Spawn after despawn failed: %v", err)
		}
	})

	t.Run("Mismatched prefab table reported on client", func(t *testing.T) {
		hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
		srvTx := hub.AddPeer(1)
		cliTx := hub.AddPeer(2)

		srvWorld := entities.NewWorld()
		cliWorld := entities.NewWorld()

		srvPrefabs, _, _ := newTestPrefabs()
		// Client registers different prefab name for kind 1!
		wrongSoldier := entities.NewPrefab("medic")
		cliPrefabs := map[uint16]*entities.Prefab{
			1: wrongSoldier,
			2: entities.NewPrefab("crate"),
		}

		rep, err := worldsync.NewWorldReplicator(netplay.NewServerWorld(srvTx), srvWorld, worldsync.ReplicatorConfig{Prefabs: srvPrefabs})
		if err != nil {
			t.Fatal(err)
		}
		defer rep.Close()
		mirror, err := worldsync.NewWorldMirror(netplay.NewClientWorld(cliTx, 1), cliWorld, worldsync.ReplicatorConfig{Prefabs: cliPrefabs})
		if err != nil {
			t.Fatal(err)
		}
		defer mirror.Close()

		if _, _, err := rep.Spawn(1, nil); err != nil {
			t.Fatal(err)
		}
		_ = rep.Step(1)
		pump(hub)
		err = mirror.Poll()
		if !errors.Is(err, worldsync.ErrPrefabTableMismatch) {
			t.Fatalf("mirror.Poll err = %v, want ErrPrefabTableMismatch", err)
		}
		if !errors.Is(mirror.Err(), worldsync.ErrPrefabTableMismatch) {
			t.Fatalf("mirror.Err() = %v, want ErrPrefabTableMismatch", mirror.Err())
		}
		if mirror.Count() != 0 || cliWorld.Count() != 0 {
			t.Fatalf("mismatched entity should not spawn: mirror=%d world=%d", mirror.Count(), cliWorld.Count())
		}
	})

	t.Run("Refused unknown kind on client reported", func(t *testing.T) {
		hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
		srvTx := hub.AddPeer(1)
		cliTx := hub.AddPeer(2)

		cliWorld := entities.NewWorld()
		cliPrefabs, _, _ := newTestPrefabs()
		cliNet := netplay.NewClientWorld(cliTx, 1)
		mirror, err := worldsync.NewWorldMirror(cliNet, cliWorld, worldsync.ReplicatorConfig{Prefabs: cliPrefabs})
		if err != nil {
			t.Fatal(err)
		}
		defer mirror.Close()

		// Craft a raw server entity with matching tableHash but an unregistered kind 77.
		srvNet := netplay.NewServerWorld(srvTx)
		// Build a valid frame with matching tableHash by spawning kind 1 on a temporary replicator
		// and overriding Kind on ServerWorld before Step.
		tmpWorld := entities.NewWorld()
		tmpPrefabs, _, _ := newTestPrefabs()
		tmpRep, err := worldsync.NewWorldReplicator(srvNet, tmpWorld, worldsync.ReplicatorConfig{Prefabs: tmpPrefabs})
		if err != nil {
			t.Fatal(err)
		}
		defer tmpRep.Close()
		_, id, err := tmpRep.Spawn(1, nil)
		if err != nil {
			t.Fatal(err)
		}
		st, _ := srvNet.Entity(id)
		st.Kind = 77 // unknown on client!
		srvNet.Update(id, st)

		_ = srvNet.Step(1)
		pump(hub)

		err = mirror.Poll()
		if !errors.Is(err, worldsync.ErrUnknownKind) {
			t.Fatalf("mirror.Poll err = %v, want ErrUnknownKind", err)
		}
		if mirror.Count() != 0 || cliWorld.Count() != 0 {
			t.Fatalf("unknown kind should not spawn: mirror=%d world=%d", mirror.Count(), cliWorld.Count())
		}
	})

	t.Run("OnSpawnData error rolls back spawned entity", func(t *testing.T) {
		hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
		srvTx := hub.AddPeer(1)
		cliTx := hub.AddPeer(2)

		srvWorld := entities.NewWorld()
		cliWorld := entities.NewWorld()
		srvPrefabs, _, _ := newTestPrefabs()
		cliPrefabs, _, _ := newTestPrefabs()

		sentinel := errors.New("bad spawn payload")
		rep, _ := worldsync.NewWorldReplicator(netplay.NewServerWorld(srvTx), srvWorld, worldsync.ReplicatorConfig{Prefabs: srvPrefabs})
		defer rep.Close()
		mirror, _ := worldsync.NewWorldMirror(netplay.NewClientWorld(cliTx, 1), cliWorld, worldsync.ReplicatorConfig{
			Prefabs: cliPrefabs,
			OnSpawnData: func(uint16, entities.Entity, netplay.EntityID, []byte) error {
				return sentinel
			},
		})
		defer mirror.Close()

		_, _, _ = rep.Spawn(1, []byte("corrupt"))
		_ = rep.Step(1)
		pump(hub)

		if err := mirror.Poll(); !errors.Is(err, sentinel) {
			t.Fatalf("mirror.Poll err = %v, want sentinel", err)
		}
		if cliWorld.Count() != 0 || mirror.Count() != 0 {
			t.Fatalf("failed OnSpawnData should roll back entity: world=%d mirror=%d", cliWorld.Count(), mirror.Count())
		}
	})
}

func TestLayoutCodecAndQuantizedLayoutDocumentAndFallback(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTx := hub.AddPeer(1)
	cliTx := hub.AddPeer(2)

	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	// Register only Health as an entities JSON codec; Transform3D uses LayoutDocument quantized codec,
	// and Aim uses an explicit binary LayoutCodec (neither registered with entities.RegisterCodec!).
	_ = entities.RegisterCodec[Health](srvWorld, "health")
	_ = entities.RegisterCodec[Health](cliWorld, "health")

	minV, maxV := -512.0, 512.0
	layouts := &netplay.LayoutDocument{
		Version: netplay.LayoutVersion,
		Layouts: []netplay.EntityLayout{
			{
				Kind: 1,
				Name: "soldier",
				Fields: []netplay.LayoutField{
					{
						Name:        "transform",
						Type:        "vec3",
						Quant:       &netplay.LayoutQuantization{Min: &minV, Max: &maxV, Bits: 16},
						Sync:        netplay.SyncAlways,
						Interpolate: netplay.InterpolateLinear,
					},
				},
			},
		},
	}

	aimCodec := worldsync.LayoutCodec[Aim]{
		Encode: func(v Aim) ([]byte, error) {
			var b [8]byte
			binary.LittleEndian.PutUint32(b[0:4], math.Float32bits(v.Yaw))
			binary.LittleEndian.PutUint32(b[4:8], math.Float32bits(v.Pitch))
			return b[:], nil
		},
		Decode: func(data []byte) (Aim, error) {
			if len(data) != 8 {
				return Aim{}, errors.New("bad aim length")
			}
			return Aim{
				Yaw:   math.Float32frombits(binary.LittleEndian.Uint32(data[0:4])),
				Pitch: math.Float32frombits(binary.LittleEndian.Uint32(data[4:8])),
			}, nil
		},
	}

	srvPrefabs, _, _ := newTestPrefabs()
	cliPrefabs, _, _ := newTestPrefabs()

	rep, err := worldsync.NewWorldReplicator(netplay.NewServerWorld(srvTx), srvWorld, worldsync.ReplicatorConfig{
		Prefabs: srvPrefabs,
		Layouts: layouts,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rep.Close()

	mirror, err := worldsync.NewWorldMirror(netplay.NewClientWorld(cliTx, 1), cliWorld, worldsync.ReplicatorConfig{
		Prefabs: cliPrefabs,
		Layouts: layouts,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer mirror.Close()

	// Unregistered component without layout codec returns ErrCodecNotFound.
	if err := worldsync.Sync[Team](rep, worldsync.OnChange); !errors.Is(err, worldsync.ErrCodecNotFound) {
		t.Fatalf("Sync[Team] without codec err = %v, want ErrCodecNotFound", err)
	}

	for _, target := range []worldsync.SyncTarget{rep, mirror} {
		if err := worldsync.Sync[Health](target, worldsync.OnChange); err != nil {
			t.Fatalf("Sync[Health]: %v", err)
		}
		// Transform3D picks up quantized binary vec3 codec from layouts automatically!
		if err := worldsync.Sync[Transform3D](target, "", worldsync.WithName[Transform3D]("transform")); err != nil {
			t.Fatalf("Sync[Transform3D]: %v", err)
		}
		if err := worldsync.Sync[Aim](target, worldsync.OnChange, worldsync.WithName[Aim]("aim"), worldsync.WithCodec(aimCodec)); err != nil {
			t.Fatalf("Sync[Aim]: %v", err)
		}
	}

	e, id, err := rep.Spawn(1, nil, worldsync.WithSetup(func(w *entities.World, e entities.Entity) {
		entities.Set(w, e, Health{HP: 77, Max: 100})
		entities.Set(w, e, Transform3D{X: 123.5, Y: -45.25, Z: 200.0})
		entities.Set(w, e, Aim{Yaw: 1.25, Pitch: -0.5})
	}))
	if err != nil {
		t.Fatal(err)
	}
	_ = e

	_ = rep.Step(1)
	pump(hub)
	if err := mirror.Poll(); err != nil {
		t.Fatalf("mirror.Poll: %v", err)
	}

	ce, ok := mirror.Entity(id)
	if !ok {
		t.Fatal("client missing entity")
	}
	if hp, _ := entities.Get[Health](cliWorld, ce); hp.HP != 77 {
		t.Fatalf("Health = %+v, want HP=77", hp)
	}
	if tr, _ := entities.Get[Transform3D](cliWorld, ce); !(math.Abs(float64(tr.X-123.5)) <= 0.05) || !(math.Abs(float64(tr.Y+45.25)) <= 0.05) || !(math.Abs(float64(tr.Z-200.0)) <= 0.05) {
		t.Fatalf("quantized Transform3D = %+v, want ~{123.5 -45.25 200}", tr)
	}
	if aim, _ := entities.Get[Aim](cliWorld, ce); aim.Yaw != 1.25 || aim.Pitch != -0.5 {
		t.Fatalf("Aim = %+v, want {1.25 -0.5}", aim)
	}
}

func TestPerComponentOwnerRulesValidationClampingAndTransfer(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTx := hub.AddPeer(1)
	ownerTx := hub.AddPeer(2)
	otherTx := hub.AddPeer(3)

	srvWorld := entities.NewWorld()
	ownerWorld := entities.NewWorld()
	otherWorld := entities.NewWorld()
	registerTestCodecs(t, srvWorld)
	registerTestCodecs(t, ownerWorld)
	registerTestCodecs(t, otherWorld)

	srvPrefabs, _, _ := newTestPrefabs()
	ownerPrefabs, _, _ := newTestPrefabs()
	otherPrefabs, _, _ := newTestPrefabs()

	rejectAim := false
	rep, err := worldsync.NewWorldReplicator(netplay.NewServerWorld(srvTx), srvWorld, worldsync.ReplicatorConfig{
		Prefabs: srvPrefabs,
		OnOwnerComponent: func(peer netplay.PeerID, id netplay.EntityID, e entities.Entity, comp string) bool {
			if comp != "aim" {
				return false
			}
			if rejectAim {
				return false
			}
			// Clamp pitch to [-1.5, 1.5].
			if aim, ok := entities.Get[Aim](srvWorld, e); ok {
				if aim.Pitch > 1.5 {
					aim.Pitch = 1.5
				} else if aim.Pitch < -1.5 {
					aim.Pitch = -1.5
				}
			}
			return true
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rep.Close()

	ownerClient := netplay.NewClientWorld(ownerTx, 1)
	otherClient := netplay.NewClientWorld(otherTx, 1)
	ownerMirror, _ := worldsync.NewWorldMirror(ownerClient, ownerWorld, worldsync.ReplicatorConfig{Prefabs: ownerPrefabs})
	otherMirror, _ := worldsync.NewWorldMirror(otherClient, otherWorld, worldsync.ReplicatorConfig{Prefabs: otherPrefabs})
	defer ownerMirror.Close()
	defer otherMirror.Close()

	for _, target := range []worldsync.SyncTarget{rep, ownerMirror, otherMirror} {
		_ = worldsync.Sync[Health](target, worldsync.OnChange) // OwnerServer
		_ = worldsync.Sync[Aim](target, worldsync.Always, worldsync.WithOwner[Aim](worldsync.OwnerClient))
	}

	srvEnt, netID, err := rep.Spawn(1, nil, worldsync.WithOwnerPeer(2))
	if err != nil {
		t.Fatal(err)
	}

	// Tick 1: initial spawn reaches both owner and observer.
	_ = rep.Step(1)
	pump(hub)
	_ = ownerMirror.Poll()
	_ = otherMirror.Poll()

	ownerEnt, ok := ownerMirror.Entity(netID)
	if !ok {
		t.Fatal("owner missing entity")
	}
	otherEnt, ok := otherMirror.Entity(netID)
	if !ok {
		t.Fatal("other missing entity")
	}

	// Owner updates Aim (OwnerClient) AND tries to locally change Health (OwnerServer).
	entities.Set(ownerWorld, ownerEnt, Aim{Yaw: 2.0, Pitch: 0.5})
	entities.Set(ownerWorld, ownerEnt, Health{HP: 9999, Max: 9999})
	n, err := ownerMirror.Publish()
	if err != nil || n != 1 {
		t.Fatalf("ownerMirror.Publish = (%d, %v), want (1, nil)", n, err)
	}
	// Non-owner cannot publish.
	if err := otherMirror.PublishEntity(netID); !errors.Is(err, worldsync.ErrNotOwner) {
		t.Fatalf("otherMirror.PublishEntity err = %v, want ErrNotOwner", err)
	}

	pump(hub)
	// Server also changes authoritative Health to 80.
	entities.Set(srvWorld, srvEnt, Health{HP: 80, Max: 100})
	_ = rep.Step(2)
	pump(hub)
	_ = ownerMirror.Poll()
	_ = otherMirror.Poll()

	// Server accepted Aim and ignored client's Health; observer sees both Aim=2.0 and Health=80;
	// owner gets authoritative Health=80 without losing Aim=2.0.
	if aim, _ := entities.Get[Aim](srvWorld, srvEnt); aim.Yaw != 2.0 || aim.Pitch != 0.5 {
		t.Fatalf("server Aim = %+v, want {2.0 0.5}", aim)
	}
	if hp, _ := entities.Get[Health](srvWorld, srvEnt); hp.HP != 80 {
		t.Fatalf("server Health = %+v, want 80", hp)
	}
	if aim, _ := entities.Get[Aim](otherWorld, otherEnt); aim.Yaw != 2.0 || aim.Pitch != 0.5 {
		t.Fatalf("other Aim = %+v, want {2.0 0.5}", aim)
	}
	if hp, _ := entities.Get[Health](ownerWorld, ownerEnt); hp.HP != 80 {
		t.Fatalf("owner Health = %+v, want 80 (server-owned)", hp)
	}

	// Clamping test: owner publishes out-of-range pitch 5.0 -> server clamps to 1.5 and corrects owner.
	entities.Set(ownerWorld, ownerEnt, Aim{Yaw: 2.0, Pitch: 5.0})
	if _, err := ownerMirror.Publish(); err != nil {
		t.Fatal(err)
	}
	pump(hub)
	_ = rep.Step(3)
	pump(hub)
	_ = ownerMirror.Poll()
	if aim, _ := entities.Get[Aim](ownerWorld, ownerEnt); aim.Pitch != 1.5 {
		t.Fatalf("owner clamped Aim.Pitch = %v, want 1.5", aim.Pitch)
	}

	// Rejection test: owner publishes Yaw=9.0 while rejectAim=true -> server rejects and snaps owner back to Yaw=2.0.
	rejectAim = true
	entities.Set(ownerWorld, ownerEnt, Aim{Yaw: 9.0, Pitch: 1.0})
	if _, err := ownerMirror.Publish(); err != nil {
		t.Fatal(err)
	}
	pump(hub)
	_ = rep.Step(4)
	pump(hub)
	_ = ownerMirror.Poll()
	if aim, _ := entities.Get[Aim](ownerWorld, ownerEnt); aim.Yaw != 2.0 || aim.Pitch != 1.5 {
		t.Fatalf("owner rejected Aim = %+v, want restored {2.0 1.5}", aim)
	}

	// Authority transfer to peer 3!
	rejectAim = false
	if !rep.SetEntityOwner(srvEnt, 3) {
		t.Fatal("SetEntityOwner(3) returned false")
	}
	_ = rep.Step(5)
	pump(hub)
	_ = ownerMirror.Poll()
	_ = otherMirror.Poll()

	if err := ownerMirror.PublishEntity(netID); !errors.Is(err, worldsync.ErrNotOwner) {
		t.Fatalf("former owner should not publish after transfer: %v", err)
	}
	entities.Set(otherWorld, otherEnt, Aim{Yaw: -1.0, Pitch: 0.25})
	if err := otherMirror.PublishEntity(netID); err != nil {
		t.Fatalf("new owner PublishEntity: %v", err)
	}
	pump(hub)
	_ = rep.Step(6)
	pump(hub)
	_ = ownerMirror.Poll()
	if aim, _ := entities.Get[Aim](ownerWorld, ownerEnt); aim.Yaw != -1.0 || aim.Pitch != 0.25 {
		t.Fatalf("former owner did not receive new owner's Aim: %+v", aim)
	}

	// Forged OwnerUpdate from peer 3 attempting to overwrite server-owned Health must be rejected
	// without mutating server Health.
	forgedState, _ := otherClient.Entity(netID)
	forgedWorld := entities.NewWorld()
	registerTestCodecs(t, forgedWorld)
	forgedPrefabs, _, _ := newTestPrefabs()
	forgedSrvHub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	forgedSrv := netplay.NewServerWorld(forgedSrvHub.AddPeer(9))
	forgedRep, _ := worldsync.NewWorldReplicator(forgedSrv, forgedWorld, worldsync.ReplicatorConfig{Prefabs: forgedPrefabs})
	_ = worldsync.Sync[Health](forgedRep, worldsync.Always, worldsync.WithOwner[Health](worldsync.OwnerClient))
	_, forgedID, _ := forgedRep.Spawn(1, nil, worldsync.WithSetup(func(w *entities.World, e entities.Entity) {
		entities.Set(w, e, Health{HP: 1, Max: 100})
	}))
	forgedProps, _ := forgedSrv.Entity(forgedID)
	forgedRep.Close()
	forgedState.Props = forgedProps.Props
	if !otherClient.Publish(netID, forgedState) {
		t.Fatal("failed to send forged OwnerUpdate")
	}
	pump(hub)
	_ = rep.Step(7)
	if hp, _ := entities.Get[Health](srvWorld, srvEnt); hp.HP != 80 {
		t.Fatalf("forged client OwnerUpdate overwrote server-owned Health: got %d, want 80", hp.HP)
	}

	// Owner disconnect returns ownership to server.
	hub.RemovePeer(3)
	_ = rep.Step(8)
	if st, ok := rep.Entity(netID); !ok || !srvWorld.Alive(st) {
		t.Fatal("entity disappeared on owner disconnect")
	}
}

func TestInterpolationAndYAMLDrivenSetup(t *testing.T) {
	const yamlCfg = `version: 1
spawnLimit: 16
prefabs:
  - kind: 1
    prefab: soldier
  - kind: 2
    prefab: crate
components:
  - name: health
    sync: on_change
  - name: transform
    sync: always
    interpolate: linear
`
	doc, err := netplay.ParseReplicationYAML([]byte(yamlCfg))
	if err != nil {
		t.Fatalf("ParseReplicationYAML: %v", err)
	}

	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTx := hub.AddPeer(1)
	cliTx := hub.AddPeer(2)

	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	registerTestCodecs(t, srvWorld)
	registerTestCodecs(t, cliWorld)

	_, sSoldier, sCrate := newTestPrefabs()
	_, cSoldier, cCrate := newTestPrefabs()

	srvCfg, err := worldsync.PrefabsFromDocument(doc, map[string]*entities.Prefab{"soldier": sSoldier, "crate": sCrate})
	if err != nil {
		t.Fatalf("PrefabsFromDocument(server): %v", err)
	}
	cliCfg, err := worldsync.PrefabsFromDocument(doc, map[string]*entities.Prefab{"soldier": cSoldier, "crate": cCrate})
	if err != nil {
		t.Fatalf("PrefabsFromDocument(client): %v", err)
	}

	rep, err := worldsync.NewWorldReplicator(netplay.NewServerWorld(srvTx), srvWorld, srvCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer rep.Close()
	mirror, err := worldsync.NewWorldMirror(netplay.NewClientWorld(cliTx, 1), cliWorld, cliCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer mirror.Close()

	// Register Transform3D with typed interpolation (picks up interpolate: linear from YAML),
	// and let SyncFromDocument wire the remaining YAML components (health) automatically.
	for _, target := range []worldsync.SyncTarget{rep, mirror} {
		if err := worldsync.Sync[Transform3D](target, ""); err != nil {
			t.Fatalf("Sync[Transform3D]: %v", err)
		}
		if err := worldsync.SyncFromDocument(target); err != nil {
			t.Fatalf("SyncFromDocument: %v", err)
		}
	}

	e, id, err := rep.Spawn(1, nil, worldsync.WithSetup(func(w *entities.World, e entities.Entity) {
		entities.Set(w, e, Transform3D{X: 0, Y: 0, Z: 0})
	}))
	if err != nil {
		t.Fatal(err)
	}

	_ = rep.Step(10)
	pump(hub)
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}

	entities.Set(srvWorld, e, Transform3D{X: 100, Y: 20, Z: -40})
	_ = rep.Step(20)
	pump(hub)
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}

	// Halfway between tick 10 and tick 20 -> Transform3D should blend to {50, 10, -20}.
	mirror.Interpolate(15.0)
	ce, _ := mirror.Entity(id)
	tr, _ := entities.Get[Transform3D](cliWorld, ce)
	if !(math.Abs(float64(tr.X-50)) <= 1e-4) || !(math.Abs(float64(tr.Y-10)) <= 1e-4) || !(math.Abs(float64(tr.Z+20)) <= 1e-4) {
		t.Fatalf("Interpolate(15.0) = %+v, want {50 10 -20}", tr)
	}
}

func TestEveryCadenceAndServerRestartEpochReset(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTx := hub.AddPeer(1)
	cliTx := hub.AddPeer(2)

	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	registerTestCodecs(t, srvWorld)
	registerTestCodecs(t, cliWorld)

	srvPrefabs, _, _ := newTestPrefabs()
	cliPrefabs, _, _ := newTestPrefabs()

	srvNet := netplay.NewServerWorld(srvTx)
	cliNet := netplay.NewClientWorld(cliTx, 1)

	rep, err := worldsync.NewWorldReplicator(srvNet, srvWorld, worldsync.ReplicatorConfig{Prefabs: srvPrefabs})
	if err != nil {
		t.Fatal(err)
	}
	defer rep.Close()
	mirror, err := worldsync.NewWorldMirror(cliNet, cliWorld, worldsync.ReplicatorConfig{Prefabs: cliPrefabs})
	if err != nil {
		t.Fatal(err)
	}
	defer mirror.Close()

	for _, target := range []worldsync.SyncTarget{rep, mirror} {
		_ = worldsync.Sync[Health](target, worldsync.OnChange, worldsync.WithEvery[Health](4))
	}

	e, id, err := rep.Spawn(1, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = rep.Step(1)
	pump(hub)
	_ = mirror.Poll()

	// Change on tick 2 -> synced (first sync since spawn), change on tick 3 -> throttled until tick 6.
	entities.Set(srvWorld, e, Health{HP: 90, Max: 100})
	_ = rep.Step(2)
	pump(hub)
	_ = mirror.Poll()
	ce, _ := mirror.Entity(id)
	if hp, _ := entities.Get[Health](cliWorld, ce); hp.HP != 90 {
		t.Fatalf("tick 2 HP = %d, want 90", hp.HP)
	}

	entities.Set(srvWorld, e, Health{HP: 50, Max: 100})
	_ = rep.Step(3)
	pump(hub)
	_ = mirror.Poll()
	if hp, _ := entities.Get[Health](cliWorld, ce); hp.HP != 90 {
		t.Fatalf("tick 3 HP = %d, want 90 (throttled by every=4)", hp.HP)
	}

	_ = rep.Step(6)
	pump(hub)
	_ = mirror.Poll()
	if hp, _ := entities.Get[Health](cliWorld, ce); hp.HP != 50 {
		t.Fatalf("tick 6 HP = %d, want 50", hp.HP)
	}

	// Simulate server epoch change: old entity despawns cleanly in client world, new one spawns.
	srvNet.SetEpoch(srvNet.Epoch() + 1)
	rep.Despawn(e)
	_, newID, err := rep.Spawn(2, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = rep.Step(1)
	pump(hub)
	if err := mirror.Poll(); err != nil {
		t.Fatalf("mirror.Poll after epoch reset: %v", err)
	}
	if cliWorld.Alive(ce) {
		t.Fatal("old entity survived server epoch reset")
	}
	if ne, ok := mirror.Entity(newID); !ok || !cliWorld.Alive(ne) {
		t.Fatal("new entity missing after server epoch reset")
	}
	if mirror.Count() != 1 || cliWorld.Count() != 1 {
		t.Fatalf("counts after epoch reset: mirror=%d world=%d, want 1", mirror.Count(), cliWorld.Count())
	}
}

func TestSecurityForgedOwnerKindAndCorruptedWirePayloads(t *testing.T) {
	t.Run("Forged OwnerUpdate cannot mutate entity Kind or non-Props fields", func(t *testing.T) {
		hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
		srvTx := hub.AddPeer(1)
		ownerTx := hub.AddPeer(2)

		srvWorld := entities.NewWorld()
		ownerWorld := entities.NewWorld()
		registerTestCodecs(t, srvWorld)
		registerTestCodecs(t, ownerWorld)

		srvPrefabs, _, _ := newTestPrefabs()
		ownerPrefabs, _, _ := newTestPrefabs()

		srvNet := netplay.NewServerWorld(srvTx)
		ownerNet := netplay.NewClientWorld(ownerTx, 1)

		rep, err := worldsync.NewWorldReplicator(srvNet, srvWorld, worldsync.ReplicatorConfig{Prefabs: srvPrefabs})
		if err != nil {
			t.Fatal(err)
		}
		defer rep.Close()
		mirror, err := worldsync.NewWorldMirror(ownerNet, ownerWorld, worldsync.ReplicatorConfig{Prefabs: ownerPrefabs})
		if err != nil {
			t.Fatal(err)
		}
		defer mirror.Close()

		for _, target := range []worldsync.SyncTarget{rep, mirror} {
			_ = worldsync.Sync[Aim](target, worldsync.Always, worldsync.WithOwner[Aim](worldsync.OwnerClient))
			_ = worldsync.Sync[Health](target, worldsync.OnChange)
		}

		_, netID, err := rep.Spawn(1, nil, worldsync.WithOwnerPeer(2))
		if err != nil {
			t.Fatal(err)
		}
		_ = rep.Step(1)
		pump(hub)
		if err := mirror.Poll(); err != nil {
			t.Fatal(err)
		}

		// Attacker crafts an OwnerUpdate forging Kind=999, X=777, and corrupt Props.
		st, _ := ownerNet.Entity(netID)
		st.Kind = 999
		st.X = 777
		st.Props = []byte("not-a-worldsync-frame")
		if !ownerNet.Publish(netID, st) {
			t.Fatal("ownerNet.Publish failed")
		}
		pump(hub)
		_ = rep.Step(2)

		srvState, exists := srvNet.Entity(netID)
		if !exists {
			t.Fatal("entity disappeared on server")
		}
		if srvState.Kind != 1 {
			t.Fatalf("forged OwnerUpdate changed server entity Kind to %d, want 1", srvState.Kind)
		}
		if srvState.X != 0 {
			t.Fatalf("forged OwnerUpdate changed server entity X to %v, want 0", srvState.X)
		}

		// Also forge Kind=2 alongside valid Aim payload: Kind must still remain 1.
		ownerEnt, _ := mirror.Entity(netID)
		entities.Set(ownerWorld, ownerEnt, Aim{Yaw: 1.5, Pitch: 0.25})
		if err := mirror.PublishEntity(netID); err != nil {
			t.Fatal(err)
		}
		validSt, _ := ownerNet.Entity(netID)
		validSt.Kind = 2
		validSt.X = 123
		if !ownerNet.Publish(netID, validSt) {
			t.Fatal("ownerNet.Publish(valid+forgedKind) failed")
		}
		pump(hub)
		_ = rep.Step(3)
		srvState, _ = srvNet.Entity(netID)
		if srvState.Kind != 1 || srvState.X != 0 {
			t.Fatalf("valid Aim OwnerUpdate allowed forged Kind=%d X=%v, want Kind=1 X=0", srvState.Kind, srvState.X)
		}
	})

	t.Run("Corrupted server Props and strict JSON rejection on client never panic or leak", func(t *testing.T) {
		hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
		srvTx := hub.AddPeer(1)
		cliTx := hub.AddPeer(2)

		cliWorld := entities.NewWorld()
		registerTestCodecs(t, cliWorld)
		cliPrefabs, _, _ := newTestPrefabs()
		cliNet := netplay.NewClientWorld(cliTx, 1)
		mirror, err := worldsync.NewWorldMirror(cliNet, cliWorld, worldsync.ReplicatorConfig{Prefabs: cliPrefabs})
		if err != nil {
			t.Fatal(err)
		}
		defer mirror.Close()
		registerDefaultSyncedComponents(t, mirror)

		srvNet := netplay.NewServerWorld(srvTx)
		// Spawn raw server entity with garbage Props.
		id1 := srvNet.Spawn(netplay.EntityState{
			ComponentState: netplay.ComponentState{
				Kind:  1,
				Props: []byte{0x00, 0x01, 0x02},
			},
		})
		_ = srvNet.Step(1)
		pump(hub)
		err = mirror.Poll()
		if !errors.Is(err, worldsync.ErrMalformedPayload) {
			t.Fatalf("corrupt Props err = %v, want ErrMalformedPayload", err)
		}
		if mirror.Count() != 0 || cliWorld.Count() != 0 {
			t.Fatalf("corrupt Props leaked entity: mirror=%d world=%d", mirror.Count(), cliWorld.Count())
		}
		srvNet.Despawn(id1)

		// Spawn entity with matching tableHash but binary/JSON flag mismatch on transform.
		tmpWorld := entities.NewWorld()
		registerTestCodecs(t, tmpWorld)
		tmpPrefabs, _, _ := newTestPrefabs()
		tmpSrv := netplay.NewServerWorld(netplay.NewLoopbackHub(netplay.LoopbackConfig{}).AddPeer(9))
		tmpRep, _ := worldsync.NewWorldReplicator(tmpSrv, tmpWorld, worldsync.ReplicatorConfig{Prefabs: tmpPrefabs})
		_ = worldsync.Sync[Transform3D](tmpRep, worldsync.Always, worldsync.WithName[Transform3D]("transform"), worldsync.WithCodec(worldsync.LayoutCodec[Transform3D]{
			Encode: func(v Transform3D) ([]byte, error) { return []byte{1, 2, 3, 4}, nil },
			Decode: func(b []byte) (Transform3D, error) { return Transform3D{}, nil },
		}))
		_, tmpID, _ := tmpRep.Spawn(1, nil)
		binarySt, _ := tmpSrv.Entity(tmpID)
		tmpRep.Close()

		srvNet.Spawn(netplay.EntityState{
			ComponentState: netplay.ComponentState{
				Kind:  1,
				Props: binarySt.Props,
			},
		})
		_ = srvNet.Step(2)
		pump(hub)
		err = mirror.Poll()
		if !errors.Is(err, worldsync.ErrMalformedPayload) {
			t.Fatalf("binary/JSON mismatch err = %v, want ErrMalformedPayload", err)
		}
		if mirror.Count() != 0 || cliWorld.Count() != 0 {
			t.Fatalf("binary/JSON mismatch leaked entity: mirror=%d world=%d", mirror.Count(), cliWorld.Count())
		}
	})
}

func TestWorldMirrorLifecycleResetInterpolateAndRemoval(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTx := hub.AddPeer(1)
	cliTx := hub.AddPeer(2)

	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	registerTestCodecs(t, srvWorld)
	registerTestCodecs(t, cliWorld)

	srvPrefabs, _, _ := newTestPrefabs()
	cliPrefabs, _, _ := newTestPrefabs()

	srvNet := netplay.NewServerWorld(srvTx)
	cliNet := netplay.NewClientWorld(cliTx, 1)

	rep, err := worldsync.NewWorldReplicator(srvNet, srvWorld, worldsync.ReplicatorConfig{Prefabs: srvPrefabs})
	if err != nil {
		t.Fatal(err)
	}
	defer rep.Close()
	mirror, err := worldsync.NewWorldMirror(cliNet, cliWorld, worldsync.ReplicatorConfig{Prefabs: cliPrefabs})
	if err != nil {
		t.Fatal(err)
	}
	defer mirror.Close()

	// Invalid Sync options must return ErrInvalidConfig.
	if err := worldsync.Sync[Transform3D](rep, worldsync.Always, worldsync.WithInterpolation[Transform3D]("bogus")); !errors.Is(err, worldsync.ErrInvalidConfig) {
		t.Fatalf("invalid interpolation err = %v, want ErrInvalidConfig", err)
	}
	if err := worldsync.Sync[Transform3D](rep, worldsync.Always, worldsync.WithName[Transform3D](" transform ")); !errors.Is(err, worldsync.ErrInvalidConfig) {
		t.Fatalf("whitespace name err = %v, want ErrInvalidConfig", err)
	}

	registerDefaultSyncedComponents(t, rep)
	registerDefaultSyncedComponents(t, mirror)

	// Interpolate before any snapshot is a safe no-op.
	mirror.Interpolate(0)
	mirror.Interpolate(-10)
	mirror.Interpolate(math.NaN())
	mirror.Interpolate(math.Inf(1))

	e, id, err := rep.Spawn(1, nil, worldsync.WithSetup(func(w *entities.World, e entities.Entity) {
		entities.Set(w, e, Transform3D{X: 0, Y: 0, Z: 0})
	}))
	if err != nil {
		t.Fatal(err)
	}
	_ = rep.Step(10)
	pump(hub)
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}

	// Single snapshot (freshly spawned) + edge renderTicks must never panic or NaN.
	mirror.Interpolate(0)
	mirror.Interpolate(-5)
	mirror.Interpolate(math.NaN())
	mirror.Interpolate(math.Inf(-1))

	entities.Set(srvWorld, e, Transform3D{X: 100, Y: 0, Z: 0})
	_ = rep.Step(20)
	pump(hub)
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}

	// Interpolate halfway, then call idle Poll() (no new snapshots) -> interpolated value must persist!
	mirror.Interpolate(15.0)
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}
	ce, _ := mirror.Entity(id)
	if tr, _ := entities.Get[Transform3D](cliWorld, ce); !(math.Abs(float64(tr.X-50)) <= 1e-4) {
		t.Fatalf("idle Poll overwrote interpolated Transform3D: got %+v, want X=50", tr)
	}

	// Removing an interpolated component on server must NOT be resurrected by subsequent Interpolate().
	entities.Remove[Transform3D](srvWorld, e)
	_ = rep.Step(21)
	pump(hub)
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}
	mirror.Interpolate(20.5)
	if entities.Has[Transform3D](cliWorld, ce) {
		t.Fatal("Interpolate resurrected removed Transform3D component")
	}

	// ClientWorld.Reset() followed by Poll() cleans maps and destroys entities.
	cliNet.Reset()
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}
	if mirror.Count() != 0 || cliWorld.Count() != 0 {
		t.Fatalf("after ClientWorld.Reset: mirror=%d world=%d, want 0", mirror.Count(), cliWorld.Count())
	}

	// Re-sync from tick 1 on new server epoch after Reset works cleanly.
	srvNet.SetEpoch(srvNet.Epoch() + 1)
	entities.Set(srvWorld, e, Transform3D{X: 10, Y: 0, Z: 0})
	_ = rep.Step(1)
	pump(hub)
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}
	entities.Set(srvWorld, e, Transform3D{X: 30, Y: 0, Z: 0})
	_ = rep.Step(5)
	pump(hub)
	if err := mirror.Poll(); err != nil {
		t.Fatal(err)
	}
	mirror.Interpolate(3.0)
	ce2, ok := mirror.Entity(id)
	if !ok {
		t.Fatal("entity missing after Reset + new epoch")
	}
	if tr, _ := entities.Get[Transform3D](cliWorld, ce2); !(math.Abs(float64(tr.X-20)) <= 1e-4) {
		t.Fatalf("Interpolate(3.0) after Reset = %+v, want X=20", tr)
	}

	// Direct local cliWorld.Destroy cleans mirror maps immediately.
	cliWorld.Destroy(ce2)
	if mirror.Count() != 0 {
		t.Fatalf("mirror.Count after local Destroy = %d, want 0", mirror.Count())
	}
	if _, ok := mirror.Entity(id); ok {
		t.Fatal("mirror.Entity still returned destroyed entity")
	}
}

func TestServerSpawnRollbackOnEncodeErrorLeavesNoOrphan(t *testing.T) {
	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTx := hub.AddPeer(1)
	srvWorld := entities.NewWorld()
	prefabs, _, _ := newTestPrefabs()
	srvNet := netplay.NewServerWorld(srvTx)

	rep, err := worldsync.NewWorldReplicator(srvNet, srvWorld, worldsync.ReplicatorConfig{
		Prefabs:    prefabs,
		SpawnLimit: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rep.Close()

	failEncode := true
	if err := worldsync.Sync[Transform3D](rep, worldsync.Always, worldsync.WithName[Transform3D]("transform"), worldsync.WithCodec(worldsync.LayoutCodec[Transform3D]{
		Encode: func(v Transform3D) ([]byte, error) {
			if failEncode {
				return nil, errors.New("encode boom")
			}
			return []byte{1}, nil
		},
		Decode: func(b []byte) (Transform3D, error) { return Transform3D{}, nil },
	})); err != nil {
		t.Fatal(err)
	}

	if _, _, err := rep.Spawn(1, nil); err == nil {
		t.Fatal("expected Spawn to fail when initial encode fails")
	}
	if srvWorld.Count() != 0 || rep.Count() != 0 || len(srvNet.Entities()) != 0 {
		t.Fatalf("failed Spawn leaked entity: world=%d rep=%d server=%d", srvWorld.Count(), rep.Count(), len(srvNet.Entities()))
	}

	// SpawnLimit slot must still be free!
	failEncode = false
	if _, _, err := rep.Spawn(1, nil); err != nil {
		t.Fatalf("Spawn after failed Spawn should succeed within SpawnLimit=1: %v", err)
	}
}
