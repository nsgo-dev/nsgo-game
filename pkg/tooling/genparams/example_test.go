package genparams_test

import (
	"encoding/json"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/genparams"
)

// MapSchema resolves a generator tool's wire property names onto canonical keys; Emit validates the values and rebuilds the wire arguments the server expects.
func ExampleMap_Emit() {
	m, err := genparams.MapSchema(json.RawMessage(`{
		"type": "object",
		"properties": {
			"prompt": {"type": "string"},
			"num_images": {"type": "integer", "minimum": 1, "maximum": 4}
		},
		"required": ["prompt"]
	}`), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	out, err := m.Emit(map[string]any{
		genparams.KeyPrompt: "a slime",
		genparams.KeyCount:  2,
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	wire, err := json.Marshal(out)
	fmt.Println(string(wire), err)
	// Output: {"num_images":2,"prompt":"a slime"} <nil>
}
