//go:build !js && !wasip1 && !android && !ios

package profiler

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/gotoolchain"
)

func launchPprofHTTP(profilePath string) error {
	clean := strings.TrimSpace(profilePath)
	if clean == "" {
		return ErrNoProfileFile
	}
	if abs, err := filepath.Abs(clean); err == nil {
		clean = abs
	}
	if _, err := os.Stat(clean); err != nil {
		return fmt.Errorf("editor: profile file unavailable: %w", err)
	}
	cmd := gotoolchain.Command("tool", "pprof", "-http=localhost:0", clean)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("editor: launch go tool pprof: %w", err)
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}
