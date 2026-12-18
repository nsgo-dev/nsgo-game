package spawn_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/spawn"
)

func ExampleDirector() {
	doc, err := spawn.Parse([]byte(`version: 1
maxLive: 3
waves:
  - at: 0
    groups:
      - enemy: bat
        count: 2
        interval: 1
        ringRadius: 2
  - at: 2
    groups:
      - enemy: slime
        count: 2
        ringRadius: 1
`))
	if err != nil {
		fmt.Println(err)
		return
	}
	dir := spawn.NewDirector(doc, random.New(7))
	view := spawn.Rect{Min: spawn.Vec2{X: -10, Y: -10}, Max: spawn.Vec2{X: 10, Y: 10}}

	step := func(dt float64) {
		var names []string
		outside := true
		for _, s := range dir.Step(dt, view, spawn.Vec2{}) {
			names = append(names, fmt.Sprintf("%s@wave%d", s.Enemy, s.Wave))
			outside = outside && !view.Contains(s.Position)
		}
		fmt.Printf("t=%.1f %v live=%d outside=%v\n", dir.State().Elapsed, names, dir.Live(), outside)
	}
	step(0.5)
	step(1)
	// The second slime waits: maxLive is 3.
	step(1)
	// Two enemies die, which frees room under the cap.
	dir.SetLive(1)
	step(0.5)
	// Output:
	// t=0.5 [bat@wave0] live=1 outside=true
	// t=1.5 [bat@wave0] live=2 outside=true
	// t=2.5 [slime@wave1] live=3 outside=true
	// t=3.0 [slime@wave1] live=2 outside=true
}
