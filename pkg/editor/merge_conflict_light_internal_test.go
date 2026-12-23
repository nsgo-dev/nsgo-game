package editor

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// TestApplyLightConflictTemperature checks that resolving a light.temperature conflict copies only the temperature and leaves the destination's other light fields alone.
func TestApplyLightConflictTemperature(t *testing.T) {
	dst := &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Color: "#ff0000", Intensity: sceneformat.Float32(2), Range: 4}
	src := &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Color: "#00ff00", Temperature: sceneformat.Float32(2700), Range: 9}
	if err := sceneformat.ApplyConflictPath(dst, src, "temperature"); err != nil {
		t.Fatal(err)
	}
	if dst.Temperature == nil || *dst.Temperature != 2700 {
		t.Fatalf("temperature = %v, want 2700", dst.Temperature)
	}
	if dst.Temperature == src.Temperature {
		t.Fatal("temperature pointer is shared with the source, want a copy")
	}
	if dst.Color != "#ff0000" || dst.Range != 4 || dst.Intensity == nil || *dst.Intensity != 2 {
		t.Fatalf("other fields changed: %+v", dst)
	}
}
