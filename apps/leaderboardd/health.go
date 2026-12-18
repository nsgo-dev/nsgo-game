//go:build !js && !wasip1

package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

// newHealth returns serve's deployment endpoints: ready decides /readyz, and /metrics exports the player listener's requests and the entries of each board's current period. The metrics listener serves it; a listener that carries other routes too mounts it with Register.
func newHealth(svc *selfhost.Service, ready func(context.Context) error, requests *servicehealth.Requests, log *slog.Logger) *servicehealth.Health {
	h := servicehealth.New(ready)
	h.AddCollector(requests.Collect)
	h.AddCollector(func(ctx context.Context, w io.Writer) {
		fmt.Fprintf(w, "# HELP nsgo_leaderboard_entries Accounts with a score in the board's current period.\n")
		fmt.Fprintf(w, "# TYPE nsgo_leaderboard_entries gauge\n")
		for _, info := range svc.Boards(ctx) {
			page, err := svc.Top(ctx, info.Board.Name, "", 0, 1)
			if err != nil {
				log.Warn("leaderboardd: metrics", "board", info.Board.Name, "err", err)
				continue
			}
			fmt.Fprintf(w, "nsgo_leaderboard_entries{%s} %d\n", servicehealth.Label("board", info.Board.Name), page.Total)
		}
	})
	return h
}

// dirReady returns the readiness check of a file store: ready while dir is a directory the process can still reach.
func dirReady(dir string) func(context.Context) error {
	return func(context.Context) error {
		fi, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return fmt.Errorf("%s is not a directory", dir)
		}
		return nil
	}
}
