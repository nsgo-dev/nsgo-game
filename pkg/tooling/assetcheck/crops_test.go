package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/farming"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckCropsDocuments(t *testing.T) {
	const valid = `version: 1
crops:
  - id: turnip
    stages: 3
    daysPerStage: 2
    frames: [turnip_seed, turnip_sprout, turnip_ripe]
  - id: tomato
    stages: 4
    daysPerStage: 3
`
	// The tomato's frames list three frames for four stages, on line 10.
	const frameMismatch = `version: 1
crops:
  - id: turnip
    stages: 3
    daysPerStage: 2
    frames: [turnip_seed, turnip_sprout, turnip_ripe]
  - id: tomato
    stages: 4
    daysPerStage: 3
    frames: [tomato_seed, tomato_sprout, tomato_ripe]
`

	t.Run("valid crops file passes and is counted", func(t *testing.T) {
		rep, err := assetcheck.Check(fstest.MapFS{"data/farm.crops.yaml": {Data: []byte(valid)}})
		if err != nil {
			t.Fatal(err)
		}
		if !rep.OK() || rep.Crops != 1 {
			t.Fatalf("Crops = %d, Problems = %+v; want 1 file and no problems", rep.Crops, rep.Problems)
		}
		if !strings.Contains(rep.Summary(), "1 crops file") {
			t.Fatalf("Summary = %q, want 1 crops file", rep.Summary())
		}
	})

	t.Run("frame count differing from stage count reports file and line", func(t *testing.T) {
		rep, err := assetcheck.Check(fstest.MapFS{"data/farm.crops.yaml": {Data: []byte(frameMismatch)}})
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Problems) != 1 {
			t.Fatalf("Problems = %+v, want one", rep.Problems)
		}
		p := rep.Problems[0]
		if p.File != "data/farm.crops.yaml" || p.Line != 10 || !strings.Contains(p.Message, "crops[1].frames") || !strings.Contains(p.Message, "3 frames for 4 stages") {
			t.Fatalf("problem = %+v, want data/farm.crops.yaml:10 crops[1].frames", p)
		}
	})

	t.Run("crops.yaml naming the crops schema is checked", func(t *testing.T) {
		data := "# Crops of the valley.\n" + farming.CropsSchemaComment + "\n" + frameMismatch
		rep, err := assetcheck.Check(fstest.MapFS{"data/crops.yaml": {Data: []byte(data)}})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Crops != 1 || len(rep.Problems) != 1 || rep.Problems[0].File != "data/crops.yaml" || rep.Problems[0].Line != 12 {
			t.Fatalf("Crops = %d, Problems = %+v; want one problem at data/crops.yaml:12", rep.Crops, rep.Problems)
		}
	})

	t.Run("a game's own crops.yaml without the schema comment is left alone", func(t *testing.T) {
		// farm2d's data/crops.yaml is its own format, with fields farming does not define.
		own := "version: 1\ncrops:\n  - id: turnip\n    name: Turnip\n    seed: turnip-seeds\n    stages: 4\n    daysPerStage: 1\n"
		rep, err := assetcheck.Check(fstest.MapFS{"data/crops.yaml": {Data: []byte(own)}})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Crops != 0 || !rep.OK() {
			t.Fatalf("Crops = %d, Problems = %+v; want the file unchecked", rep.Crops, rep.Problems)
		}
	})

	t.Run("a schema comment after content does not count", func(t *testing.T) {
		data := "version: 1\n" + farming.CropsSchemaComment + "\ncrops: []\n"
		rep, err := assetcheck.Check(fstest.MapFS{"data/other.yaml": {Data: []byte(data)}})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Crops != 0 {
			t.Fatalf("Crops = %d, want 0", rep.Crops)
		}
	})
}
