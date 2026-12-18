package gamecli

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/storecapture"
)

var captureCommand = &command{
	name: "capture", args: "[project]", summary: "Render and check the store screenshots and covers a YAML capture plan describes from its scenes and input recordings",
	define: func(a *app, fs *flag.FlagSet) func() error {
		planPath := fs.String("plan", storecapture.DefaultPlanPath, "capture plan `file` relative to the project")
		shotName := fs.String("shot", "", "capture or check only the named `shot`")
		out := fs.String("out", storecapture.DefaultMediaDir, "media `directory` relative to the project")
		checkOnly := fs.Bool("check", false, "check existing images against the plan without rendering")
		return func() error {
			if fs.NArg() > 1 {
				return usagef("capture accepts at most one project directory")
			}
			dir := "."
			if fs.NArg() == 1 {
				dir = fs.Arg(0)
			}
			return runCapture(a.stdout, dir, *planPath, *shotName, *out, *checkOnly)
		}
	},
}

// runCapture delegates to storecapture.Run, the code path shared with the editor's Build and Release screen.
func runCapture(stdout io.Writer, dir, planPath, shotName, out string, checkOnly bool) error {
	res, err := storecapture.Run(context.Background(), storecapture.RunOptions{
		ProjectDir: dir,
		PlanPath:   planPath,
		OutDir:     out,
		ShotName:   shotName,
		CheckOnly:  checkOnly,
	})
	if err != nil {
		return err
	}
	n := len(res.Images)
	if res.Rendered {
		noun := "images"
		if n == 1 {
			noun = "image"
		}
		fmt.Fprintf(stdout, "game capture: rendered %d %s for %s in %s\n", n, noun, res.PlanPath, res.OutDir)
		return nil
	}
	noun := "images match"
	if n == 1 {
		noun = "image matches"
	}
	fmt.Fprintf(stdout, "game capture: %d %s %s in %s\n", n, noun, res.PlanPath, res.OutDir)
	return nil
}
