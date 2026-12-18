package gamewidget_test

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// TestHeadlessPackagesExcludeDesktopAndUI checks that gamewidget and the packages scene programs use without a window link neither NSGo's desktop nor its ui package, on every desktop, mobile and web target (#3670).
func TestHeadlessPackagesExcludeDesktopAndUI(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("go toolchain subprocess is unavailable on js/wasm")
	}
	packages := []string{
		"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget",
		"github.com/nsgo-dev/nsgo-game/pkg/resource",
		"github.com/nsgo-dev/nsgo-game/pkg/animclip",
		"github.com/nsgo-dev/nsgo-game/pkg/sceneformat",
		"github.com/nsgo-dev/nsgo-game/pkg/scenemodel",
	}
	forbidden := []string{"github.com/nsgo-dev/nsgo/desktop", "github.com/nsgo-dev/nsgo/ui"}
	for _, target := range []struct {
		name string
		env  []string
	}{
		{name: "native"},
		{name: "darwin", env: []string{"GOOS=darwin", "GOARCH=arm64"}},
		{name: "linux", env: []string{"GOOS=linux", "GOARCH=amd64"}},
		{name: "windows", env: []string{"GOOS=windows", "GOARCH=amd64"}},
		{name: "android", env: []string{"GOOS=android", "GOARCH=arm64"}},
		{name: "ios", env: []string{"GOOS=ios", "GOARCH=arm64"}},
		{name: "js/wasm", env: []string{"GOOS=js", "GOARCH=wasm"}},
	} {
		t.Run(target.name, func(t *testing.T) {
			cmd := exec.Command("go", append([]string{"list", "-deps"}, packages...)...)
			cmd.Env = append(os.Environ(), "GOFLAGS=", "CGO_ENABLED=0")
			cmd.Env = append(cmd.Env, target.env...)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("go list -deps: %v\n%s", err, out)
			}
			for line := range strings.Lines(string(out)) {
				dep := strings.TrimSpace(line)
				if dep == "github.com/nsgo-dev/nsgo-game/pkg/gameui" {
					t.Errorf("headless packages depend on %s, which imports desktop and ui", dep)
				}
				for _, f := range forbidden {
					if dep == f || strings.HasPrefix(dep, f+"/") {
						t.Errorf("headless packages depend on %s", dep)
					}
				}
			}
		})
	}
}
