package cuefx_test

import (
	"fmt"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/cues"
	"github.com/nsgo-dev/nsgo-game/pkg/cues/cuefx"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
)

func ExampleNewRunner() {
	cueSet, _ := cues.Parse([]byte(`version: 1
cues:
  - tag: cue.status.burning
    whileActive: true
    particles:
      file: fx/burning.particles.yaml
    sound:
      file: sfx/burning.sound.yaml
      loop: true
`))
	fxFS := fstest.MapFS{
		"fx/burning.particles.yaml": {Data: []byte("version: 1\nrate: 15\nmaxParticles: 16\nlifetimeMin: 100ms\nlifetimeMax: 100ms\n")},
	}
	runner, _ := cuefx.NewRunner(cueSet, cuefx.Config{
		FS: fxFS,
		PlaySound: func(s cues.Sound, ev cues.Event) func() {
			fmt.Println("start", s.File, ev.Target)
			return func() { fmt.Println("stop", s.File, ev.Target) }
		},
	})

	sf, _ := stats.Parse([]byte(`version: 2
stats:
  - name: health
    base: 100
effects:
  - name: burn
    kind: timed
    steps: 2
    cue: cue.status.burning
`))
	sheet, _ := sf.NewSheet()
	unwatch := runner.WatchSheet(sheet, "hero")
	defer unwatch()

	burn, _ := sf.Effect("burn")
	_, _ = sheet.Apply("trap", burn)
	fmt.Println("active emitters:", runner.PoolStats().Active)
	sheet.Step()
	sheet.Step()
	fmt.Println("active emitters:", runner.PoolStats().Active)

	// Output:
	// start sfx/burning.sound.yaml hero
	// active emitters: 1
	// stop sfx/burning.sound.yaml hero
	// active emitters: 0
}
