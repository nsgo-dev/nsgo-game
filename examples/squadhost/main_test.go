package main

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func waitUntil(t *testing.T, timeout time.Duration, step func(), cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if step != nil {
			step()
		}
		if cond() {
			return
		}
		time.Sleep(3 * time.Millisecond)
	}
	t.Fatal(msg)
}

func TestReplicationYAMLCanonicalRoundTrip(t *testing.T) {
	doc, err := netplay.ParseReplicationYAML(replicationYAML)
	if err != nil {
		t.Fatalf("ParseReplicationYAML: %v", err)
	}
	encoded, err := netplay.EncodeReplicationYAML(doc)
	if err != nil {
		t.Fatalf("EncodeReplicationYAML: %v", err)
	}
	if !bytes.Equal(encoded, replicationYAML) {
		t.Fatalf("embedded net/replication.yaml is not canonical:\ngot:\n%s\nwant:\n%s", encoded, replicationYAML)
	}
}

func TestSquadHostEndToEndWithLateJoinOwnerUpdateAndDespawn(t *testing.T) {
	doc, err := netplay.ParseReplicationYAML(replicationYAML)
	if err != nil {
		t.Fatalf("ParseReplicationYAML: %v", err)
	}

	tr := newLoopbackHostTransport()
	sh, err := newSquadHost(tr, doc, 100)
	if err != nil {
		t.Fatalf("newSquadHost: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- sh.host.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Host.Run: %v", err)
		}
	}()

	// Peer 2 joins first and receives the shared supply crate + its own soldier.
	c1, err := newSquadClient(tr.dial(), 1, doc)
	if err != nil {
		t.Fatalf("newSquadClient(1): %v", err)
	}
	defer c1.mirror.Close()

	waitUntil(t, 3*time.Second, func() {
		tr.hub.Advance(5 * time.Millisecond)
		if err := c1.mirror.Poll(); err != nil {
			t.Fatalf("c1.mirror.Poll: %v", err)
		}
	}, func() bool {
		return c1.mirror.Count() == 2
	}, "client 1 never received crate + own soldier")

	// Find peer 2's owned soldier entity and publish a client-authored Aim (with pitch > 1.5 to verify server clamping).
	var c1SoldierID netplay.EntityID
	var c1SoldierEnt entities.Entity
	for id, tag := range c1.spawnTags {
		if tag == "peer-2" {
			c1SoldierID = id
			c1SoldierEnt, _ = c1.mirror.Entity(id)
		}
	}
	if c1SoldierID == 0 {
		t.Fatalf("client 1 missing peer-2 soldier in spawnTags=%v", c1.spawnTags)
	}

	entities.Set(c1.world, c1SoldierEnt, Aim{Yaw: 1.25, Pitch: 3.0})
	if err := c1.mirror.PublishEntity(c1SoldierID); err != nil {
		t.Fatalf("c1 PublishEntity: %v", err)
	}

	// Wait for server clamp to correct pitch to 1.5 on client 1.
	waitUntil(t, 3*time.Second, func() {
		tr.hub.Advance(5 * time.Millisecond)
		if err := c1.mirror.Poll(); err != nil {
			t.Fatalf("c1.mirror.Poll(clamp): %v", err)
		}
	}, func() bool {
		aim, ok := entities.Get[Aim](c1.world, c1SoldierEnt)
		return ok && aim.Yaw == 1.25 && aim.Pitch == 1.5
	}, "client 1 never received clamped Aim from Host")

	// Late joiner (Peer 3) connects while the room is already running.
	c2, err := newSquadClient(tr.dial(), 1, doc)
	if err != nil {
		t.Fatalf("newSquadClient(2): %v", err)
	}
	defer c2.mirror.Close()

	// Late joiner should receive all 3 live entities: supply crate, peer-2 soldier (with clamped Aim), and peer-3 soldier.
	waitUntil(t, 3*time.Second, func() {
		tr.hub.Advance(5 * time.Millisecond)
		if err := c1.mirror.Poll(); err != nil {
			t.Fatalf("c1.mirror.Poll(late): %v", err)
		}
		if err := c2.mirror.Poll(); err != nil {
			t.Fatalf("c2.mirror.Poll(late): %v", err)
		}
	}, func() bool {
		if c2.mirror.Count() != 3 || c1.mirror.Count() != 3 {
			return false
		}
		e, ok := c2.mirror.Entity(c1SoldierID)
		if !ok {
			return false
		}
		aim, ok := entities.Get[Aim](c2.world, e)
		return ok && aim.Yaw == 1.25 && aim.Pitch == 1.5
	}, "late joiner never received all 3 live entities with replicated Aim")

	// Peer 2 disconnects -> Host despawns peer-2's soldier -> Peer 3 sees it despawn cleanly.
	tr.disconnect(c1.peerID)
	waitUntil(t, 3*time.Second, func() {
		tr.hub.Advance(5 * time.Millisecond)
		if err := c2.mirror.Poll(); err != nil {
			t.Fatalf("c2.mirror.Poll(despawn): %v", err)
		}
	}, func() bool {
		_, stillThere := c2.mirror.Entity(c1SoldierID)
		return c2.mirror.Count() == 2 && !stillThere
	}, "client 2 never saw disconnected peer 2 soldier despawn")
}
