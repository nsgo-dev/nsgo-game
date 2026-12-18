package farming_test

import (
	"github.com/nsgo-dev/nsgo-game/pkg/farming"
	"testing"
	"time"
)

func TestCalendarAdvancesAcrossSeason(t *testing.T) {
	c := farming.Calendar{Seasons: []farming.Season{{ID: "spring", Days: 2}, {ID: "summer", Days: 3}}, Day: 2, Hour: 23}
	days, err := c.Advance(2 * time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if days != 1 || c.Season != 1 || c.Day != 1 || c.Hour != 1 {
		t.Fatalf("calendar = %#v, days=%d", c, days)
	}
}

func TestCropAdvancesOnlyWhenWatered(t *testing.T) {
	k := farming.CropKind{ID: "turnip", Stages: 3, DaysPerStage: 2}
	c := farming.Crop{Kind: "turnip"}
	for i := 0; i < 2; i++ {
		ripe, err := c.WateredDay(k)
		if err != nil || ripe {
			t.Fatalf("day %d: ripe=%v err=%v", i, ripe, err)
		}
	}
	if c.Stage != 1 {
		t.Fatalf("stage=%d, want 1", c.Stage)
	}
	if ripe, _ := c.WateredDay(k); ripe || c.Stage != 1 {
		t.Fatalf("partial stage advanced unexpectedly: %#v", c)
	}
	if ripe, _ := c.WateredDay(k); !ripe || c.Stage != 2 {
		t.Fatalf("crop did not ripen: %#v", c)
	}
}

func TestWateredDayRejectsInvalidCropProgress(t *testing.T) {
	kind := farming.CropKind{ID: "turnip", Stages: 3, DaysPerStage: 2}
	for _, crop := range []farming.Crop{
		{Kind: "turnip", Stage: -1},
		{Kind: "turnip", Stage: 3},
		{Kind: "turnip", Days: -1},
		{Kind: "turnip", Days: 2},
	} {
		if _, err := crop.WateredDay(kind); err == nil {
			t.Fatalf("WateredDay(%+v) accepted invalid progress", crop)
		}
	}
}
