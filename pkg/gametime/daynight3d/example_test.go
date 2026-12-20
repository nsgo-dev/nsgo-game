package daynight3d_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/gametime"
	"github.com/nsgo-dev/nsgo-game/pkg/gametime/daynight3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func ExampleApplyLightRig() {
	clk, _ := gametime.NewClock(gametime.DefaultCalendar())
	clk.SkipTo(12)
	sample := gametime.DefaultDayNight().SampleClock(clk)

	var sun render3d.DirectionalLight
	var rig render3d.LightRig
	daynight3d.ApplyDirectional(sample, &sun)
	daynight3d.ApplyLightRig(sample, &rig)

	fmt.Printf("intensity=%.2f valid3d=%v\n", sun.Intensity, sun.Validate() == nil && rig.Validate() == nil)
	// Output:
	// intensity=1.35 valid3d=true
}
