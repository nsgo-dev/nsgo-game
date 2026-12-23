package farming_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/farming"
	"github.com/nsgo-dev/nsgo-game/pkg/gametime"
)

func Example_clock() {
	// gametime owns the day clock and seasons; farming only grows crops once per watered day.
	clock, err := gametime.NewClock(nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	turnip := farming.CropKind{ID: "turnip", Stages: 3, DaysPerStage: 2}
	crop := farming.Crop{Kind: "turnip"}
	if _, err := clock.Every(1, func(d gametime.Date) {
		ripe, err := crop.WateredDay(turnip)
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Printf("%s day %d: stage %d ripe %t\n", d.SeasonName, d.Day, crop.Stage, ripe)
	}); err != nil {
		fmt.Println(err)
		return
	}
	for range 4 {
		clock.Step(clock.DayLength)
	}
	// Output:
	// spring day 2: stage 0 ripe false
	// spring day 3: stage 1 ripe false
	// spring day 4: stage 1 ripe false
	// spring day 5: stage 2 ripe true
}

func ExampleCrop_WateredDay() {
	turnip := farming.CropKind{ID: "turnip", Stages: 3, DaysPerStage: 2}
	crop := farming.Crop{Kind: "turnip"}
	// The crop grows one stage every two watered days and is ripe at its last stage.
	for day := 1; day <= 4; day++ {
		ripe, err := crop.WateredDay(turnip)
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Printf("day %d: stage %d ripe %t\n", day, crop.Stage, ripe)
	}
	// Output:
	// day 1: stage 0 ripe false
	// day 2: stage 1 ripe false
	// day 3: stage 1 ripe false
	// day 4: stage 2 ripe true
}

func ExampleCrop_Frame() {
	book, err := farming.ParseCrops([]byte(`version: 1
crops:
  - id: turnip
    stages: 3
    daysPerStage: 1
    frames: [turnip_seed, turnip_sprout, turnip_ripe]
`))
	if err != nil {
		fmt.Println(err)
		return
	}
	turnip, _ := book.Kind("turnip")
	crop := farming.Crop{Kind: "turnip"}
	// Each watered day moves the crop to its next stage, and Frame names the sprite that draws it.
	for day := 0; day <= 2; day++ {
		frame, _ := crop.Frame(turnip)
		fmt.Printf("day %d: %s\n", day, frame)
		if _, err := crop.WateredDay(turnip); err != nil {
			fmt.Println(err)
			return
		}
	}
	// Output:
	// day 0: turnip_seed
	// day 1: turnip_sprout
	// day 2: turnip_ripe
}
