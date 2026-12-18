package assets_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assets"
)

// Layout places measured asset groups into the main package, named subpackages and remote files as the delivery settings say, and returns a deterministic report.
func ExampleLayout() {
	delivery := &project.AssetDelivery{
		Main:        []string{"boot"},
		Subpackages: map[string][]string{"chapter": {"level"}},
		Remote:      []string{"music"},
	}
	report, err := assets.Layout(delivery, []assets.Group{
		{Name: "boot", Files: []assets.File{{Path: "boot.bin", Bytes: 8}}},
		{Name: "level", Files: []assets.File{{Path: "z.bin", Bytes: 4}, {Path: "a.bin", Bytes: 5}}},
		{Name: "music", Files: []assets.File{{Path: "music.ogg", Bytes: 30}}},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(report.Main.Name, report.Main.Bytes, len(report.Subpackages), report.TotalBytes, report.RemoteBytes, len(report.Remote))
	// Output: main 8 1 17 30 1
}
