package lan_test

import (
	"fmt"
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/online/lan"
)

// A host validates its advertisement and publishes TXT as the discovery record's metadata; the map is printed in sorted key order.
func ExampleGame_TXT() {
	g := lan.Game{Name: "Cave Run", Type: "_game._udp", Version: "1.2.0", Port: 7777, Players: 1, Capacity: 4}
	if err := g.Validate(); err != nil {
		fmt.Println(err)
		return
	}
	txt := g.TXT()
	for _, k := range slices.Sorted(maps.Keys(txt)) {
		fmt.Printf("%s=%s\n", k, txt[k])
	}
	// Output:
	// name=Cave Run
	// password=false
	// players=1/4
	// transport=udp
	// version=1.2.0
}

// Validate refuses an advertisement without a name or with more players than it has room for.
func ExampleGame_Validate() {
	fmt.Println(lan.Game{Type: "_game._udp", Port: 7777}.Validate())
	fmt.Println(lan.Game{Name: "Cave Run", Type: "_game._udp", Port: 7777, Players: 5, Capacity: 4}.Validate())
	// Output:
	// lan: invalid game advertisement
	// lan: invalid player counts
}

// Addr and WebSocketURL format discovered endpoints for netplay.DialUDP and netplay.DialWebSocket.
func ExampleGame_Addr() {
	udp := lan.Game{Address: "192.168.1.42", Port: 7777, Type: "_game._udp"}
	ws := lan.Game{Address: "host.local.", Port: 8080, Type: "_game._tcp", Transport: lan.TransportWebSocket}
	fmt.Println(udp.Addr())
	fmt.Println(ws.WebSocketURL("/play"))
	// Output:
	// 192.168.1.42:7777
	// ws://host.local.:8080/play
}
