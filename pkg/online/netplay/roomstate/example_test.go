package roomstate_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/roomstate"
)

func ExampleState_Delta() {
	s := roomstate.New()
	s.Set("score", 0, roomstate.ViewAll, "", "")
	s.Set("alice.hand", []string{"7H", "KS"}, roomstate.ViewOwner, "alice", "")
	s.Set("red.plan", "rush", roomstate.ViewTeam, "", "red")
	s.Set("deck", 40, roomstate.ViewServer, "", "")

	// Each viewer gets a full state filtered to the fields it may see.
	alice, aliceVersion, _ := s.Delta(0, "alice", "red")
	bob, bobVersion, _ := s.Delta(0, "bob", "blue")
	fmt.Println(string(alice))
	fmt.Println(string(bob))

	// Later deltas carry only the changes, and a deleted field as null to those who saw it.
	s.Set("score", 10, roomstate.ViewAll, "", "")
	s.Delete("alice.hand")
	alice, _, _ = s.Delta(aliceVersion, "alice", "red")
	bob, _, _ = s.Delta(bobVersion, "bob", "blue")
	fmt.Println(string(alice))
	fmt.Println(string(bob))
	// Output:
	// {"version":4,"fields":{"alice.hand":["7H","KS"],"red.plan":"rush","score":0}}
	// {"version":4,"fields":{"score":0}}
	// {"version":6,"fields":{"alice.hand":null,"score":10}}
	// {"version":6,"fields":{"score":10}}
}
