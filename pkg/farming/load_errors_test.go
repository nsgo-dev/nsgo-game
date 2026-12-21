package farming_test

import (
	"errors"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/farming"
)

func TestCropsLoadErrors(t *testing.T) {
	t.Run("unknown field", func(t *testing.T) {
		data := []byte("version: 1\ncrops:\n  - id: turnip\n    stages: 3\n    daysPerStage: 2\n    color: red\n")
		_, err := farming.ParseCrops(data)
		loaderrtest.Expect(t, err, "", 6)
	})

	t.Run("frame count differs from stage count", func(t *testing.T) {
		data := []byte("version: 1\ncrops:\n  - id: turnip\n    stages: 3\n    daysPerStage: 2\n    frames: [turnip_seed, turnip_ripe]\n")
		_, err := farming.ParseCrops(data)
		loaderrtest.ExpectField(t, err, "", data, "crops[0].frames")
		if !errors.Is(err, farming.ErrInvalidCrop) {
			t.Errorf("errors.Is(err, ErrInvalidCrop) = false (err: %v)", err)
		}
	})

	t.Run("duplicate crop id", func(t *testing.T) {
		data := []byte("version: 1\ncrops:\n  - id: turnip\n    stages: 3\n    daysPerStage: 2\n  - id: turnip\n    stages: 2\n    daysPerStage: 1\n")
		_, err := farming.ParseCrops(data)
		loaderrtest.ExpectField(t, err, "", data, "crops[1].id")
	})

	t.Run("unsupported version", func(t *testing.T) {
		data := []byte("version: 2\ncrops:\n  - id: turnip\n    stages: 3\n    daysPerStage: 2\n")
		_, err := farming.ParseCrops(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})

	t.Run("LoadCropsFS names file on parse error", func(t *testing.T) {
		data := []byte("version: 1\ncrops:\n  - id: turnip\n    stages: 0\n    daysPerStage: 2\n")
		fsys := fstest.MapFS{"data/crops.yaml": &fstest.MapFile{Data: data}}
		_, err := farming.LoadCropsFS(fsys, "data/crops.yaml")
		loaderrtest.ExpectField(t, err, "data/crops.yaml", data, "crops[0].stages")
	})

	t.Run("LoadCropsFS names file on missing file", func(t *testing.T) {
		_, err := farming.LoadCropsFS(fstest.MapFS{}, "data/crops.yaml")
		loaderrtest.Expect(t, err, "data/crops.yaml", 0)
	})
}
