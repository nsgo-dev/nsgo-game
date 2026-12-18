// Package storetest is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package storetest runs the contract test suite every realtime.Store
// implementation (MemoryStore, sqlitestore, pgstore, or a custom store) must
// pass: monotonic IDs, newest-first cursor pagination, account isolation,
// recipient-only deletion, reserved negative codes, JSON content cloning,
// validation refusals, and concurrent access.
package storetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
)

// Run runs the realtime.Store contract suite against fresh stores opened by open.
func Run(t *testing.T, open func(t *testing.T) realtime.Store) {
	t.Helper()

	t.Run("SaveGetListCursorAndDelete", func(t *testing.T) {
		s := open(t)
		ctx := context.Background()
		t0 := time.Date(2026, 5, 1, 12, 0, 0, 123000000, time.UTC)

		saved := make([]realtime.Notification, 0, 5)
		codes := []int{
			realtime.CodeFriendRequest,
			realtime.CodeGroupJoinRequest,
			realtime.CodeTournamentRoundEnd,
			0,
			42,
		}
		for i, code := range codes {
			payload := json.RawMessage(fmt.Sprintf(`{"index":%d}`, i))
			n, err := s.Save(ctx, realtime.Notification{
				To:         "alice",
				Code:       code,
				Subject:    fmt.Sprintf("msg-%d", i),
				Sender:     "bob",
				Content:    payload,
				Persistent: true,
				Created:    t0.Add(time.Duration(i) * time.Second),
			})
			if err != nil {
				t.Fatalf("Save[%d]: %v", i, err)
			}
			// Mutating caller payload must not alter stored content.
			payload[0] = 'X'
			if n.ID == 0 {
				t.Fatalf("Save[%d] assigned zero ID", i)
			}
			if i > 0 && n.ID <= saved[i-1].ID {
				t.Fatalf("IDs not strictly increasing: %d <= %d", n.ID, saved[i-1].ID)
			}
			if !n.Persistent {
				t.Fatalf("Save[%d] did not preserve Persistent=true", i)
			}
			saved = append(saved, n)
		}

		// Save a notification for another account to verify isolation.
		other, err := s.Save(ctx, realtime.Notification{
			To:         "bob",
			Code:       realtime.CodeReward,
			Subject:    "bob-only",
			Persistent: true,
		})
		if err != nil {
			t.Fatalf("Save(bob): %v", err)
		}

		// Get returns exact saved copy including reserved negative code and JSON content.
		got, err := s.Get(ctx, "alice", saved[0].ID)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if got.Code != realtime.CodeFriendRequest || got.Subject != "msg-0" || got.Sender != "bob" || string(got.Content) != `{"index":0}` {
			t.Fatalf("Get = %+v, want friend request msg-0", got)
		}
		if !got.Created.Equal(t0) {
			t.Fatalf("Created = %v, want %v", got.Created, t0)
		}

		// Cross-account Get and Delete are refused with ErrNotFound.
		if _, err := s.Get(ctx, "alice", other.ID); !errors.Is(err, realtime.ErrNotFound) {
			t.Fatalf("cross-account Get err = %v, want ErrNotFound", err)
		}
		if err := s.Delete(ctx, "alice", other.ID); !errors.Is(err, realtime.ErrNotFound) {
			t.Fatalf("cross-account Delete err = %v, want ErrNotFound", err)
		}

		// Cursor pagination walks all 5 rows newest first in pages of 2.
		var listed []realtime.Notification
		cursor := ""
		pages := 0
		for {
			page, err := s.List(ctx, "alice", cursor, 2)
			if err != nil {
				t.Fatalf("List(cursor=%q): %v", cursor, err)
			}
			pages++
			listed = append(listed, page.Notifications...)
			if page.NextCursor == "" {
				break
			}
			cursor = page.NextCursor
			if pages > 10 {
				t.Fatal("pagination did not terminate")
			}
		}
		if pages != 3 || len(listed) != 5 {
			t.Fatalf("pages=%d len=%d, want 3 pages and 5 rows", pages, len(listed))
		}
		for i, n := range listed {
			want := saved[len(saved)-1-i]
			if n.ID != want.ID || n.Code != want.Code || n.Subject != want.Subject {
				t.Fatalf("listed[%d] = %+v, want %+v", i, n, want)
			}
		}

		// Exact page-size multiple leaves NextCursor empty.
		exact, err := s.List(ctx, "alice", "", 5)
		if err != nil {
			t.Fatalf("List(exact): %v", err)
		}
		if len(exact.Notifications) != 5 || exact.NextCursor != "" {
			t.Fatalf("exact page = len %d next=%q, want len 5 empty nextCursor", len(exact.Notifications), exact.NextCursor)
		}

		// Delete removes only the targeted row; a second Delete returns ErrNotFound.
		if err := s.Delete(ctx, "alice", saved[2].ID); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if err := s.Delete(ctx, "alice", saved[2].ID); !errors.Is(err, realtime.ErrNotFound) {
			t.Fatalf("second Delete err = %v, want ErrNotFound", err)
		}
		if _, err := s.Get(ctx, "alice", saved[2].ID); !errors.Is(err, realtime.ErrNotFound) {
			t.Fatalf("Get after Delete err = %v, want ErrNotFound", err)
		}
		afterDel, err := s.List(ctx, "alice", "", 10)
		if err != nil {
			t.Fatalf("List after Delete: %v", err)
		}
		if len(afterDel.Notifications) != 4 {
			t.Fatalf("len after Delete = %d, want 4", len(afterDel.Notifications))
		}
	})

	t.Run("ValidationAndErrors", func(t *testing.T) {
		s := open(t)
		ctx := context.Background()

		if _, err := s.Save(ctx, realtime.Notification{Code: 1}); !errors.Is(err, realtime.ErrInvalidNotification) {
			t.Fatalf("missing To err = %v, want ErrInvalidNotification", err)
		}
		if _, err := s.Save(ctx, realtime.Notification{To: "alice", Content: json.RawMessage(`{bad`)}); !errors.Is(err, realtime.ErrInvalidNotification) {
			t.Fatalf("invalid JSON content err = %v, want ErrInvalidNotification", err)
		}
		if _, err := s.List(ctx, "alice", "not-a-number", 10); !errors.Is(err, realtime.ErrInvalidCursor) {
			t.Fatalf("bad cursor err = %v, want ErrInvalidCursor", err)
		}
		if _, err := s.List(ctx, "alice", "0", 10); !errors.Is(err, realtime.ErrInvalidCursor) {
			t.Fatalf("zero cursor err = %v, want ErrInvalidCursor", err)
		}
		if _, err := s.List(ctx, "", "", 10); !errors.Is(err, realtime.ErrInvalidAccount) {
			t.Fatalf("empty account err = %v, want ErrInvalidAccount", err)
		}
		if err := s.Delete(ctx, "alice", 9999); !errors.Is(err, realtime.ErrNotFound) {
			t.Fatalf("missing Delete err = %v, want ErrNotFound", err)
		}

		// High uint64 IDs (> math.MaxInt64) must not overflow signed SQL casts.
		saved, err := s.Save(ctx, realtime.Notification{To: "high", Code: 1, Persistent: true})
		if err != nil {
			t.Fatalf("Save(high): %v", err)
		}
		if _, err := s.Get(ctx, "high", math.MaxUint64); !errors.Is(err, realtime.ErrNotFound) {
			t.Fatalf("Get(MaxUint64) err = %v, want ErrNotFound", err)
		}
		if err := s.Delete(ctx, "high", math.MaxUint64); !errors.Is(err, realtime.ErrNotFound) {
			t.Fatalf("Delete(MaxUint64) err = %v, want ErrNotFound", err)
		}
		page, err := s.List(ctx, "high", strconv.FormatUint(math.MaxUint64, 10), 10)
		if err != nil {
			t.Fatalf("List(MaxUint64 cursor): %v", err)
		}
		if len(page.Notifications) != 1 || page.Notifications[0].ID != saved.ID {
			t.Fatalf("List(MaxUint64 cursor) = %+v, want [%d]", page, saved.ID)
		}
	})

	t.Run("ConcurrentSavesAndLists", func(t *testing.T) {
		s := open(t)
		ctx := context.Background()
		const workers = 4
		const perWorker = 8

		var wg sync.WaitGroup
		errs := make(chan error, workers*perWorker)
		for w := range workers {
			wg.Add(1)
			go func(worker int) {
				defer wg.Done()
				for i := range perWorker {
					if _, err := s.Save(ctx, realtime.Notification{
						To:         "concurrent",
						Code:       worker*100 + i,
						Subject:    "concurrent",
						Persistent: true,
					}); err != nil {
						errs <- err
						return
					}
					if _, err := s.List(ctx, "concurrent", "", 5); err != nil {
						errs <- err
						return
					}
				}
			}(w)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Fatalf("concurrent op failed: %v", err)
		}

		page, err := s.List(ctx, "concurrent", "", workers*perWorker+5)
		if err != nil {
			t.Fatalf("final List: %v", err)
		}
		if len(page.Notifications) != workers*perWorker {
			t.Fatalf("saved count = %d, want %d", len(page.Notifications), workers*perWorker)
		}
	})
}
