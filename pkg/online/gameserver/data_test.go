package gameserver_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
)

func TestRoomKeepsEpochAndDataTogetherThroughResultCommit(t *testing.T) {
	var tables datatable.Set
	if err := tables.Reload(); err != nil {
		t.Fatal(err)
	}
	rooms := gameserver.NewRooms()
	room, err := rooms.Create(2, false)
	if err != nil {
		t.Fatal(err)
	}
	first := tables.Current()
	if err := room.StartWithData(first); !errors.Is(err, gameserver.ErrRoomNotFound) {
		t.Fatalf("start without members returned %v", err)
	}
	if epoch, data := room.MatchData(); epoch != 0 || data != nil {
		t.Fatalf("failed start pinned epoch %d and data %v", epoch, data)
	}
	if _, err := rooms.Join(room.ID(), 1); err != nil {
		t.Fatal(err)
	}
	if err := room.StartWithData(first); err != nil {
		t.Fatal(err)
	}
	if err := tables.Reload(); err != nil {
		t.Fatal(err)
	}
	room.End()
	epoch, data := room.MatchData()
	if epoch != 1 || data != first || data.Version() != 1 {
		t.Fatalf("first match ended with epoch %d and data version %d", epoch, data.Version())
	}

	results := gameserver.NewResultsBackend()
	result := gameserver.ResultCommit{
		MatchID:     "room-1-match-1",
		Epoch:       epoch,
		DataVersion: data.Version(),
		Wallet:      []gameserver.WalletGrant{{Account: "player", Currency: "coins", Amount: 5}},
	}
	receipt, err := results.Commit(t.Context(), result)
	if err != nil || !receipt.Applied || receipt.Epoch != epoch || receipt.DataVersion != data.Version() {
		t.Fatalf("first commit receipt = %+v, error = %v", receipt, err)
	}
	if err := room.StartWithData(tables.Current()); err != nil {
		t.Fatal(err)
	}
	nextEpoch, nextData := room.MatchData()
	if nextEpoch != 2 || nextData.Version() != 2 {
		t.Fatalf("new match epoch %d and data version %d", nextEpoch, nextData.Version())
	}
	receipt, err = results.Commit(t.Context(), result)
	if err != nil || receipt.Applied || receipt.Epoch != 1 || receipt.DataVersion != 1 {
		t.Fatalf("identical retry receipt = %+v, error = %v", receipt, err)
	}
	wrong := result
	wrong.Epoch = nextEpoch
	if _, err := results.Commit(t.Context(), wrong); !errors.Is(err, gameserver.ErrResultConflict) {
		t.Fatalf("retry with wrong epoch returned %v", err)
	}
	wrong = result
	wrong.DataVersion = nextData.Version()
	if _, err := results.Commit(t.Context(), wrong); !errors.Is(err, gameserver.ErrResultConflict) {
		t.Fatalf("retry with wrong data version returned %v", err)
	}
	if balance := results.Balance("player", "coins"); balance != 5 {
		t.Fatalf("balance after conflicting retries = %d", balance)
	}
	room.End()
	if err := room.Start(); err != nil {
		t.Fatal(err)
	}
	if epoch, data := room.MatchData(); epoch != 3 || data != nil {
		t.Fatalf("ordinary Start pinned epoch %d and data %v", epoch, data)
	}
}

func TestRunnerPinsItsMatchTablesUntilTheMatchStops(t *testing.T) {
	type item struct {
		Damage int `table:"damage"`
	}
	tables := datatable.NewSet(nil)
	path := filepath.Join(t.TempDir(), "items.yaml")
	if err := datatable.RegisterTable[item](tables, "items", path); err != nil {
		t.Fatal(err)
	}
	load := func(t *testing.T, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := tables.Reload(); err != nil {
			t.Fatal(err)
		}
	}
	load(t, "version: 1\nrows: [{damage: 10}]\n")
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		first := &gameserver.Match{}
		oldTicks := make(chan *datatable.Snapshot)
		first.Update = func(time.Duration) {
			select {
			case oldTicks <- first.Data:
			case <-ctx.Done():
			}
		}
		r := &gameserver.Runner{Data: tables, Matches: []*gameserver.Match{first}}
		done := make(chan error, 1)
		go func() {
			done <- r.Run(ctx)
		}()

		original := <-oldTicks
		load(t, "version: 1\nrows: [{damage: 20}]\n")
		newTicks := make(chan struct{}, 1)
		second := &gameserver.Match{Update: func(time.Duration) {
			select {
			case newTicks <- struct{}{}:
			default:
			}
		}}
		stopNext := r.Start(second)
		<-newTicks
		stopNext()
		stillOriginal := <-oldTicks
		stop()
		if err := <-done; err != nil {
			t.Fatal(err)
		}

		if stillOriginal != original || original.Version() != 1 || datatable.Rows[item](original, "items")[0].Damage != 10 {
			t.Fatal("the running match did not retain its original data")
		}
		if second.Data.Version() != 2 || datatable.Rows[item](second.Data, "items")[0].Damage != 20 {
			t.Fatal("the new match did not see the published reload")
		}
	})
}
