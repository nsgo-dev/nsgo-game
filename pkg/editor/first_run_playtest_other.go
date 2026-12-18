//go:build ios || android || js

package editor

import (
	"context"
	"io"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/playtest"
)

func runFirstRunPlaytestCommand(_ context.Context, _ string, _ io.Writer) (*playtest.Report, error) {
	return nil, errFirstRunPlaytestUnsupported
}
