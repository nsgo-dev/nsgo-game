package progression_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/progression"
)

func Example() {
	pack, err := progression.Parse([]byte(`version: 1
levels:
  - {id: meadow, stars: 3}
  - {id: cave, stars: 3, unlockAt: 2}
  - {id: summit, stars: 3, unlockAt: 5}
`))
	if err != nil {
		fmt.Println(err)
		return
	}

	// A player with three stars in total has opened the first two levels.
	for _, l := range pack.Levels {
		fmt.Println(l.ID, pack.Unlocked(l.ID, 3))
	}
	fmt.Println("unknown", pack.Unlocked("secret", 99))

	// Encode writes the canonical form, which parses back to the same pack.
	data, err := progression.Encode(pack)
	if err != nil {
		fmt.Println(err)
		return
	}
	again, err := progression.Parse(data)
	fmt.Println(len(again.Levels), err)
	// Output:
	// meadow true
	// cave true
	// summit false
	// unknown false
	// 3 <nil>
}

func ExampleParse_invalid() {
	_, err := progression.Parse([]byte("version: 1\nlevels:\n  - {id: meadow, stars: 4}\n"))
	// The error names the field to fix.
	if le, ok := loaderr.As(err); ok {
		fmt.Println(le.Field)
	}
	// Output:
	// levels[0].stars
}

func ExampleParseManifest() {
	manifest, err := progression.ParseManifest([]byte(`version: 1
packs:
  - id: meadow
    name:
      en: Meadow
    levels:
      - id: meadow-1
        stars:
          metric: moves
          direction: lower
          two: 5
          three: 3
      - id: meadow-2
        unlock:
          after: [meadow-1]
`))
	if err != nil {
		fmt.Println(err)
		return
	}

	progress := progression.NewProgress(manifest)
	progress.Record("meadow-1", progression.Result{Value: progression.Metric(3)})
	next, ok := progress.Next(progression.UnlockContext{})
	fmt.Println(progress.Stars("meadow-1"), progress.Unlocked("meadow-2", progression.UnlockContext{}), ok, next.ID)
	// Output:
	// 3 true true meadow-2
}
