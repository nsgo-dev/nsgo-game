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
