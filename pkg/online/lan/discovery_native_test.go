//go:build !js

package lan_test

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/lan"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestAdvertiseAndBrowseWithNSGoTestDriver(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks the headless DNS-SD test driver")
	}

	udpHost := lan.Game{
		Name:      "Ana's Game",
		Type:      "_caverun._udp",
		Version:   "1.2.0",
		Port:      7777,
		Transport: lan.TransportUDP,
		Players:   1,
		Capacity:  4,
		Password:  false,
		State:     "waiting",
		Info:      map[string]string{"mode": "coop"},
	}
	udpSvc, err := udpHost.LocalService()
	if err != nil {
		t.Fatalf("LocalService(udp): %v", err)
	}
	udpSvc.Host = "ana.local."

	wsHost := lan.Game{
		Name:      "Bob's Lobby",
		Type:      "_caverun._udp",
		Version:   "1.2.0",
		Port:      8080,
		Transport: lan.TransportWebSocket,
		Players:   3,
		Capacity:  4,
		Password:  true,
		State:     "waiting",
	}
	wsSvc, err := wsHost.LocalService()
	if err != nil {
		t.Fatalf("LocalService(ws): %v", err)
	}
	wsSvc.Host = "192.168.1.20"

	otherSvc := core.LocalService{
		Name: "Unrelated",
		Type: "_other._tcp",
		Host: "other.local.",
		Port: 9000,
	}

	var found []lan.Event
	var adv *lan.Advertisement

	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		adv, err = lan.Advertise(cx, udpHost)
		if err != nil {
			t.Fatalf("lan.Advertise: %v", err)
		}
		if err := adv.SetPlayers(2); err != nil {
			t.Fatalf("adv.SetPlayers: %v", err)
		}
		if got := adv.Game(); got.Players != 2 {
			t.Fatalf("adv.Game().Players = %d, want 2", got.Players)
		}
		if _, err := lan.Browse(cx, "_caverun._udp", func(ev lan.Event) {
			found = append(found, ev)
		}); err != nil {
			t.Fatalf("lan.Browse: %v", err)
		}
		return core.View{}
	}, nsgotest.LocalServices(otherSvc, udpSvc, wsSvc))

	if len(found) != 2 {
		t.Fatalf("got %d browse events, want 2: %+v", len(found), found)
	}
	if found[0].Err != nil || found[0].Removed {
		t.Fatalf("unexpected event[0]: %+v", found[0])
	}
	if found[0].Game.Name != "Ana's Game" || found[0].Game.Addr() != "ana.local.:7777" || found[0].Game.Transport != lan.TransportUDP || found[0].Game.Players != 1 || found[0].Game.Capacity != 4 || found[0].Game.Info["mode"] != "coop" {
		t.Fatalf("event[0].Game = %+v", found[0].Game)
	}
	if found[1].Game.Name != "Bob's Lobby" || found[1].Game.WebSocketURL("/game") != "ws://192.168.1.20:8080/game" || found[1].Game.Transport != lan.TransportWebSocket || !found[1].Game.Password {
		t.Fatalf("event[1].Game = %+v", found[1].Game)
	}
	adv.Stop()
}

func TestNilScopeReturnsErrDiscoveryUnavailable(t *testing.T) {
	if _, err := lan.Advertise(nil, lan.Game{Name: "Host", Type: "_g._udp", Port: 7777}); !errors.Is(err, lan.ErrDiscoveryUnavailable) {
		t.Fatalf("Advertise(nil) = %v, want ErrDiscoveryUnavailable", err)
	}
	if _, err := lan.Browse(nil, "_g._udp", nil); !errors.Is(err, lan.ErrDiscoveryUnavailable) {
		t.Fatalf("Browse(nil) = %v, want ErrDiscoveryUnavailable", err)
	}
}
