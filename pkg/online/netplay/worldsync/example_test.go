package worldsync_test

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/worldsync"
)

func ExampleWorldReplicator() {
	type HP struct {
		Value int `json:"value"`
	}

	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvTx := hub.AddPeer(1)
	cliTx := hub.AddPeer(2)

	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	_ = entities.RegisterCodec[HP](srvWorld, "hp")
	_ = entities.RegisterCodec[HP](cliWorld, "hp")

	makePrefabs := func() map[uint16]*entities.Prefab {
		soldier := entities.NewPrefab("soldier")
		entities.With(soldier, HP{Value: 100})
		return map[uint16]*entities.Prefab{1: soldier}
	}

	rep, _ := worldsync.NewWorldReplicator(netplay.NewServerWorld(srvTx), srvWorld, worldsync.ReplicatorConfig{
		Prefabs: makePrefabs(),
	})
	defer rep.Close()
	_ = worldsync.Sync[HP](rep, worldsync.OnChange)

	mirror, _ := worldsync.NewWorldMirror(netplay.NewClientWorld(cliTx, 1), cliWorld, worldsync.ReplicatorConfig{
		Prefabs: makePrefabs(),
	})
	defer mirror.Close()
	_ = worldsync.Sync[HP](mirror, worldsync.OnChange)

	srvEntity, netID, _ := rep.Spawn(1, nil)
	entities.Set(srvWorld, srvEntity, HP{Value: 85})
	_ = rep.Step(1)
	hub.Advance(time.Millisecond)
	_ = mirror.Poll()

	cliEntity, _ := mirror.Entity(netID)
	hp, _ := entities.Get[HP](cliWorld, cliEntity)
	fmt.Printf("mirrored=%d hp=%d\n", mirror.Count(), hp.Value)
	// Output:
	// mirrored=1 hp=85
}

func ExamplePredictInput() {
	type Transform3D struct {
		X float32 `json:"x"`
		Y float32 `json:"y"`
		Z float32 `json:"z"`
	}

	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()
	_ = entities.RegisterCodec[Transform3D](srvWorld, "transform3d")
	_ = entities.RegisterCodec[Transform3D](cliWorld, "transform3d")

	makePrefabs := func() map[uint16]*entities.Prefab {
		hero := entities.NewPrefab("hero")
		entities.With(hero, Transform3D{})
		return map[uint16]*entities.Prefab{1: hero}
	}

	rep, _ := worldsync.NewWorldReplicator(netplay.NewServerWorld(hub.AddPeer(1)), srvWorld, worldsync.ReplicatorConfig{Prefabs: makePrefabs()})
	defer rep.Close()
	_ = worldsync.Sync[Transform3D](rep, worldsync.Always)

	mirror, _ := worldsync.NewWorldMirror(netplay.NewClientWorld(hub.AddPeer(2), 1), cliWorld, worldsync.ReplicatorConfig{Prefabs: makePrefabs()})
	defer mirror.Close()
	_ = worldsync.Sync[Transform3D](mirror, worldsync.Always)
	_ = worldsync.SmoothPredicted[Transform3D](mirror)
	mirror.SetReconciliationConfig(worldsync.ReconciliationConfig{SmoothingRate: 15, MaxSmoothDistance: 10})

	srvE, netID, _ := rep.Spawn(1, nil)
	_ = rep.Step(1)
	_ = mirror.Poll()

	move := func(w *entities.World, e entities.Entity, dz float32) {
		t, _ := entities.Get[Transform3D](w, e)
		entities.Set(w, e, Transform3D{X: t.X, Y: t.Y, Z: t.Z + dz})
	}
	seq1 := worldsync.PredictInput(mirror, netID, 0, float32(4), move)
	_ = worldsync.PredictInput(mirror, netID, 0, float32(4), move)

	entities.Set(srvWorld, srvE, Transform3D{Z: 3})
	rep.SetPeerInputSeq(2, seq1)
	_ = rep.Step(2)
	_ = mirror.Poll()

	cliE, _ := mirror.Entity(netID)
	sim, _ := entities.Get[Transform3D](cliWorld, cliE)
	render, _ := worldsync.PredictedRenderState[Transform3D](mirror, netID)
	fmt.Printf("pending=%d simZ=%.1f renderZ=%.1f\n", mirror.PendingPredictions(netID), sim.Z, render.Z)
	// Output:
	// pending=1 simZ=7.0 renderZ=8.0
}

func ExampleReplicatorConfig_WireVersion() {
	type Pos3 struct{ X, Y, Z float32 }
	type Quat struct{ X, Y, Z, W float32 }

	lo, hi := -500.0, 500.0
	layouts := &netplay.LayoutDocument{
		Version: 1,
		Layouts: []netplay.EntityLayout{{
			Kind: 1,
			Name: "drone",
			Fields: []netplay.LayoutField{
				{Name: "position_3d", Type: "vec3", Quant: &netplay.LayoutQuantization{Min: &lo, Max: &hi, Bits: 10}},
				{Name: "orientation", Type: "quat", Quant: &netplay.LayoutQuantization{Bits: 10}},
			},
		}},
	}

	hub := netplay.NewLoopbackHub(netplay.LoopbackConfig{})
	srvNet := netplay.NewServerWorld(hub.AddPeer(1))
	cliNet := netplay.NewClientWorld(hub.AddPeer(2), 1)
	srvWorld := entities.NewWorld()
	cliWorld := entities.NewWorld()

	makePrefabs := func() map[uint16]*entities.Prefab {
		p := entities.NewPrefab("drone")
		entities.With(p, Pos3{X: 10, Y: 20, Z: 30})
		entities.With(p, Quat{X: 0, Y: 0, Z: 0, W: 1})
		return map[uint16]*entities.Prefab{1: p}
	}

	rep, _ := worldsync.NewWorldReplicator(srvNet, srvWorld, worldsync.ReplicatorConfig{
		Prefabs:     makePrefabs(),
		Layouts:     layouts,
		WireVersion: worldsync.WireFormatV2,
		TransformExtractor: func(w *entities.World, e entities.Entity) (float32, float32, float32, bool) {
			p, ok := entities.Get[Pos3](w, e)
			if !ok {
				return 0, 0, 0, false
			}
			return p.X, p.Y, p.Z, true
		},
	})
	defer rep.Close()
	mirror, _ := worldsync.NewWorldMirror(cliNet, cliWorld, worldsync.ReplicatorConfig{
		Prefabs:     makePrefabs(),
		Layouts:     layouts,
		WireVersion: worldsync.WireFormatV2,
	})
	defer mirror.Close()

	for _, target := range []worldsync.SyncTarget{rep, mirror} {
		_ = worldsync.Sync[Pos3](target, worldsync.Always, worldsync.WithName[Pos3]("position_3d"))
		_ = worldsync.Sync[Quat](target, worldsync.Always, worldsync.WithName[Quat]("orientation"))
	}

	srvNet.SetInterestProvider(&netplay.GridInterest3D{
		CellSize:    50,
		MaxDistance: 100,
		Position:    rep.Position3D,
		Focus:       func(netplay.PeerID) (netplay.PeerView3D, bool) { return netplay.PeerView3D{}, true },
	})

	_, id, _ := rep.Spawn(1, nil)
	_ = rep.Step(1)
	_ = mirror.Poll()

	st, _ := srvNet.Entity(id)
	fmt.Printf("mirrored=%d propsBytes=%d\n", mirror.Count(), len(st.Props))
	// Output:
	// mirrored=1 propsBytes=26
}
