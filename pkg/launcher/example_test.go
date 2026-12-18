package launcher_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/launcher"
)

func ExampleParseConfig() {
	raw := []byte("version: 1\nlanguage: en\nstartPage: home\ndefaultEngine: v0.5.0\n")
	cfg, err := launcher.ParseConfig(raw)
	if err != nil {
		panic(err)
	}
	fmt.Println(cfg.Version, cfg.Language, cfg.DefaultEngine)
	// Output:
	// 1 en v0.5.0
}
