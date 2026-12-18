package mergegame_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/mergegame"
)

func Example() {
	doc, err := mergegame.Parse([]byte(`version: 1
chains:
  - id: tools
    tiers:
      - {id: pebble, value: 1}
      - {id: axe, value: 4}
  - id: plants
    tiers:
      - {id: seed, value: 1}
      - {id: sprout, value: 3}
      - {id: tree, value: 10}
`))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(doc.ChainIDs(), doc.SortedChainIDs())

	// Merging two items of a tier yields the next tier, until the chain's last one.
	tier := "seed"
	for {
		next, ok := doc.Next("plants", tier)
		if !ok {
			fmt.Println(tier, "is the top tier")
			break
		}
		fmt.Printf("%s -> %s (value %d)\n", tier, next.ID, next.Value)
		tier = next.ID
	}
	// Output:
	// [tools plants] [plants tools]
	// seed -> sprout (value 3)
	// sprout -> tree (value 10)
	// tree is the top tier
}

func ExampleDocument_Validate() {
	doc := mergegame.Document{Version: 1, Chains: []mergegame.Chain{{ID: "gems", Tiers: []mergegame.Tier{{ID: "shard", Value: 2}}}}}
	fmt.Println(doc.Validate())
	// Output:
	// chains[0].tiers: mergegame: chain "gems" needs at least two tiers; fix: list at least two tiers
}

func ExampleBoard_Move() {
	chains, _ := mergegame.Parse([]byte(`version: 1
chains:
  - id: plants
    tiers:
      - {id: seed, value: 1}
      - {id: sprout, value: 3}
`))
	seed := mergegame.Item{Chain: "plants", Tier: "seed"}
	board, _ := mergegame.NewBoard(3, 1)
	_ = board.Place(mergegame.Cell{X: 0, Y: 0}, seed)
	_ = board.Place(mergegame.Cell{X: 2, Y: 0}, seed)

	// Dragging one seed onto the other merges them into a sprout.
	move, _ := board.Move(chains, mergegame.Cell{X: 0, Y: 0}, mergegame.Cell{X: 2, Y: 0})
	fmt.Println(move.Kind, move.Item)

	sale, _ := board.Sell(chains, mergegame.Cell{X: 2, Y: 0})
	fmt.Println("sold for", sale.Value)
	back, _ := board.UndoSell()
	fmt.Println("back on", back.Cell)

	// Save the board after every move.
	data, _ := mergegame.EncodeBoard(board.State())
	fmt.Print(string(data))
	// Output:
	// merged plants/sprout
	// sold for 3
	// back on (2,0)
	// version: 1
	// width: 3
	// height: 1
	// items:
	//   - x: 2
	//     "y": 0
	//     chain: plants
	//     tier: sprout
}
