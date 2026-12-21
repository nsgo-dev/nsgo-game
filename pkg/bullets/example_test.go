package bullets_test

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/bullets"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
)

func Example() {
	file, err := bullets.Parse([]byte(`version: 1
patterns:
  - name: bloom
    kind: ring
    frame: orb
    count: 12
    speed: 90
    spin: 15
    shots: 3
    interval: 200ms
    lifetime: 2s
    radius: 4
`))
	if err != nil {
		panic(err)
	}
	field := bullets.NewField(testAtlas(), 64)
	field.Bounds = math2d.Rect{W: 320, H: 240}
	bloom, _ := file.Pattern("bloom")
	boss, err := bullets.NewEmitter(field, bloom, 1)
	if err != nil {
		panic(err)
	}
	boss.X, boss.Y = 160, 60

	// Each fixed step: move the field, then fire; draw with field.Draw(d) in the canvas.
	for range 30 {
		field.Update(time.Second / 60)
		boss.Update(time.Second / 60)
	}
	fmt.Println(boss.Shots(), field.Len(), boss.Done())
	// Output: 3 36 true
}

func ExampleFile_NewEmitter() {
	file, err := bullets.Parse([]byte(`version: 1
patterns:
  - name: shell
    kind: ring
    count: 1
    speed: 120
    angle: 90
    shots: 1
    lifetime: 500ms
    then:
      pattern: burst
  - name: burst
    kind: ring
    count: 8
    speed: 60
    shots: 1
    lifetime: 1s
`))
	if err != nil {
		panic(err)
	}
	field := bullets.NewField(nil, 16)
	mortar, err := file.NewEmitter(field, "shell", 1)
	if err != nil {
		panic(err)
	}
	mortar.X, mortar.Y = 160, 20

	// The shell flies down for its 500ms lifetime, then bursts into a ring of 8 where it ends.
	for range 40 {
		field.Update(time.Second / 60)
		mortar.Update(time.Second / 60)
	}
	b := field.Bullets()[0]
	fmt.Println(field.Len(), b.Pattern, b.Age)
	// Output: 8 burst 166.66664ms
}
