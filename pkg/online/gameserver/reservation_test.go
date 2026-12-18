package gameserver

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestRoomReservationsBlockAndExpire(t *testing.T) {
	rs := NewRooms()
	now := time.Now()
	rs.Now = func() time.Time { return now }
	r, _ := rs.Create(1, false)
	res, err := rs.Reserve(r.ID(), "a", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(r.ID(), 1); !errors.Is(err, ErrRoomFull) {
		t.Fatalf("join = %v", err)
	}
	now = now.Add(2 * time.Second)
	if _, err := rs.Join(r.ID(), 1); err != nil {
		t.Fatal(err)
	}
	_ = res
}

func TestRoomClaimUsesTheReservedSeat(t *testing.T) {
	rs := NewRooms()
	now := time.Now()
	rs.Now = func() time.Time { return now }
	r, _ := rs.Create(2, false)
	if _, err := rs.Join(r.ID(), 1); err != nil {
		t.Fatal(err)
	}
	res, err := rs.Reserve(r.ID(), "a", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Join(r.ID(), 2); !errors.Is(err, ErrRoomFull) {
		t.Fatalf("join into the reserved seat = %v, want ErrRoomFull", err)
	}
	if _, err := rs.Claim(res, 3); err != nil {
		t.Fatalf("claim of a full room's reserved seat = %v", err)
	}
	if got := len(r.Members()); got != 2 {
		t.Fatalf("members = %d, want 2", got)
	}
	if _, err := rs.Claim(res, 4); !errors.Is(err, ErrRoomFull) {
		t.Fatalf("second claim of one reservation = %v, want ErrRoomFull", err)
	}
}

func TestRoomClaimRefusedByHandlerKeepsTheReservation(t *testing.T) {
	rs := NewRooms()
	now := time.Now()
	rs.Now = func() time.Time { return now }
	r, _ := rs.Create(1, false)
	r.SetHandler(&testHandler{})
	banned, err := rs.Reserve(r.ID(), "banned", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Claim(banned, 1); err == nil {
		t.Fatal("handler refusal admitted the claim")
	}
	if _, err := rs.Join(r.ID(), 2); !errors.Is(err, ErrRoomFull) {
		t.Fatalf("join after a refused claim = %v, want ErrRoomFull while the reservation is live", err)
	}
	now = now.Add(2 * time.Minute)
	if _, err := rs.Claim(banned, 1); !errors.Is(err, ErrRoomFull) {
		t.Fatalf("claim after expiry = %v, want ErrRoomFull", err)
	}
}

func TestRoomClaimRacesWithJoinsForTheLastSeat(t *testing.T) {
	for range 50 {
		rs := NewRooms()
		r, _ := rs.Create(1, false)
		res, err := rs.Reserve(r.ID(), "a", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for p := netplay.PeerID(2); p < 10; p++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _ = rs.Join(r.ID(), p)
			}()
		}
		_, claimErr := rs.Claim(res, 1)
		wg.Wait()
		if claimErr != nil {
			t.Fatalf("claim lost its reserved seat to a concurrent join: %v", claimErr)
		}
		if got := r.Members(); len(got) != 1 || got[0] != 1 {
			t.Fatalf("members = %v, want [1]", got)
		}
	}
}

func TestRoomSignalWhileSettingHandler(t *testing.T) {
	r, _ := NewRooms().Create(1, false)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 100 {
			r.SetHandler(&testHandler{})
		}
	}()
	for range 100 {
		_, _ = r.Signal(context.Background(), []byte("x"))
	}
	wg.Wait()
}
