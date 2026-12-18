package lightbake

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// TestLightLinearColorAppliesTemperature checks that static lights are tinted by their temperature the same way scenemodel tints real-time lights, so baked and real-time lighting agree.
func TestLightLinearColorAppliesTemperature(t *testing.T) {
	if got := lightLinearColor(&sceneformat.LightDoc{Kind: sceneformat.LightPoint}); got != math3d.Vec3One() {
		t.Fatalf("untinted white light = %v, want (1, 1, 1)", got)
	}
	got := lightLinearColor(&sceneformat.LightDoc{Kind: sceneformat.LightPoint, Temperature: sceneformat.Float32(2700)})
	if want := render3d.BlackbodyColor(2700); got != want {
		t.Fatalf("white light at 2700 K = %v, want %v", got, want)
	}
	red := lightLinearColor(&sceneformat.LightDoc{Kind: sceneformat.LightPoint, Color: "#ff0000", Temperature: sceneformat.Float32(9000)})
	if want := render3d.BlackbodyColor(9000).X; red != (math3d.Vec3{X: want}) {
		t.Fatalf("red light at 9000 K = %v, want (%v, 0, 0)", red, want)
	}
}
