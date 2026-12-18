package storecapture_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture"
)

// Decode reads a store capture plan; Images names every PNG the plan describes, with the size each store slot expects.
func ExamplePlan_Images() {
	plan, err := storecapture.Decode([]byte(`version: 1
shots:
  - name: title
    scene: scenes/title.scene.yaml
    frame: 30
    output: title
    sizes:
      - preset: itch_cover
`))
	if err != nil {
		fmt.Println(err)
		return
	}
	images := plan.Images()
	fmt.Println(len(images), images[0].Path, images[0].Size.Width, images[0].Size.Height)
	// Output: 1 title-630x500.png 630 500
}
