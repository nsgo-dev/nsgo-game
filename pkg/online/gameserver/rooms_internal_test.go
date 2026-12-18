package gameserver

import (
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestJoinAfterTickClosedReturnsNotFound(t *testing.T) {
	t.Run("waiting room", func(t *testing.T) {
		rs := NewRooms()
		room, err := rs.Create(2, true)
		if err != nil {
			t.Fatal(err)
		}
		if closed := rs.Tick(); !slices.Equal(closed, []uint64{room.ID()}) {
			t.Fatalf("closed = %v, want [%d]", closed, room.ID())
		}
		if _, err := rs.join(room, netplay.PeerID(1), "", nil, false); !errors.Is(err, ErrRoomNotFound) {
			t.Fatalf("join on closed room = %v, want ErrRoomNotFound", err)
		}
		if got := room.Members(); len(got) != 0 {
			t.Fatalf("closed room members = %v, want empty", got)
		}
		if rs.Leave(room.ID(), 1) {
			t.Fatal("Leave on closed room = true, want false")
		}
	})

	t.Run("ended room closed by tick", func(t *testing.T) {
		rs := NewRooms()
		room, err := rs.Create(2, false)
		if err != nil {
			t.Fatal(err)
		}
		room.End()
		if closed := rs.Tick(); !slices.Equal(closed, []uint64{room.ID()}) {
			t.Fatalf("closed = %v, want [%d]", closed, room.ID())
		}
		if _, err := rs.join(room, netplay.PeerID(1), "", nil, false); !errors.Is(err, ErrRoomNotFound) {
			t.Fatalf("join on ended+closed room = %v, want ErrRoomNotFound", err)
		}
	})
}

func TestJoinInterleavedWithTickCloseReturnsNotFound(t *testing.T) {
	cases := []struct {
		name string
		join func(rs *Rooms, r *Room, peer netplay.PeerID) (Join, error)
	}{
		{
			name: "Join",
			join: func(rs *Rooms, r *Room, peer netplay.PeerID) (Join, error) {
				return rs.Join(r.ID(), peer)
			},
		},
		{
			name: "JoinCode",
			join: func(rs *Rooms, r *Room, peer netplay.PeerID) (Join, error) {
				return rs.JoinCode(r.Code(), peer)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rs := NewRooms()
			rs.CodeGenerator = func() string { return "RACE99" }

			entered := make(chan struct{})
			proceed := make(chan struct{})
			rs.beforeJoin = func(*Room) {
				close(entered)
				<-proceed
			}

			room, err := rs.Create(2, true)
			if err != nil {
				t.Fatal(err)
			}

			joinErrCh := make(chan error, 1)
			go func() {
				_, err := tc.join(rs, room, 7)
				joinErrCh <- err
			}()

			// Wait until Join/JoinCode has looked up room under rs.mu and released rs.mu.
			<-entered
			closed := rs.Tick()
			if !slices.Equal(closed, []uint64{room.ID()}) {
				t.Fatalf("Tick closed = %v, want [%d]", closed, room.ID())
			}
			close(proceed)

			if err := <-joinErrCh; !errors.Is(err, ErrRoomNotFound) {
				t.Fatalf("%s after concurrent Tick close = %v, want ErrRoomNotFound", tc.name, err)
			}
			if got := room.Members(); len(got) != 0 {
				t.Fatalf("closed room members = %v, want empty", got)
			}
			if got := rs.List(); len(got) != 0 {
				t.Fatalf("List after close = %v, want empty", got)
			}
		})
	}
}

type blockingJoinAttemptHandler struct {
	entered chan struct{}
	proceed chan struct{}
	joined  atomic.Int64
}

func (h *blockingJoinAttemptHandler) JoinAttempt(netplay.PeerID, string, []byte) (bool, string) {
	close(h.entered)
	<-h.proceed
	return true, ""
}

func (h *blockingJoinAttemptHandler) Joined(netplay.PeerID)              { h.joined.Add(1) }
func (h *blockingJoinAttemptHandler) Left(netplay.PeerID, LeaveReason)   {}
func (h *blockingJoinAttemptHandler) Signal(data []byte) ([]byte, error) { return data, nil }
func (h *blockingJoinAttemptHandler) Terminate(time.Duration)            {}

func TestJoinInterleavedWithCloseReturnsNotFound(t *testing.T) {
	cases := []struct {
		name     string
		password string
		setup    func(t *testing.T, rs *Rooms, r *Room) Reservation
		join     func(rs *Rooms, r *Room, res Reservation, peer netplay.PeerID) (Join, error)
	}{
		{
			name: "Join",
			join: func(rs *Rooms, r *Room, _ Reservation, peer netplay.PeerID) (Join, error) {
				return rs.Join(r.ID(), peer)
			},
		},
		{
			name: "JoinCode",
			join: func(rs *Rooms, r *Room, _ Reservation, peer netplay.PeerID) (Join, error) {
				return rs.JoinCode(r.Code(), peer)
			},
		},
		{
			name:     "JoinPassword",
			password: "secret",
			join: func(rs *Rooms, r *Room, _ Reservation, peer netplay.PeerID) (Join, error) {
				return rs.JoinPassword(r.ID(), peer, "secret")
			},
		},
		{
			name: "Claim",
			setup: func(t *testing.T, rs *Rooms, r *Room) Reservation {
				t.Helper()
				res, err := rs.Reserve(r.ID(), "acct-7", time.Minute)
				if err != nil {
					t.Fatal(err)
				}
				return res
			},
			join: func(rs *Rooms, _ *Room, res Reservation, peer netplay.PeerID) (Join, error) {
				return rs.Claim(res, peer)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rs := NewRooms()
			rs.EmptyTimeout = time.Hour
			rs.CodeGenerator = func() string { return "CLOS99" }

			room, err := rs.CreateWith(0, RoomOptions{Capacity: 2, Private: true, Password: tc.password})
			if err != nil {
				t.Fatal(err)
			}
			var res Reservation
			if tc.setup != nil {
				res = tc.setup(t, rs, room)
			}

			entered := make(chan struct{})
			proceed := make(chan struct{})
			rs.beforeJoin = func(*Room) {
				close(entered)
				<-proceed
			}

			joinErrCh := make(chan error, 1)
			go func() {
				_, err := tc.join(rs, room, res, 7)
				joinErrCh <- err
			}()

			<-entered
			if !rs.Close(room.ID(), LeaveKicked) {
				t.Fatal("Close = false, want true")
			}
			close(proceed)

			if err := <-joinErrCh; !errors.Is(err, ErrRoomNotFound) {
				t.Fatalf("%s after concurrent Close = %v, want ErrRoomNotFound", tc.name, err)
			}
			if got := room.Members(); len(got) != 0 {
				t.Fatalf("closed room members = %v, want empty", got)
			}
			if got := rs.MemberCount(); got != 0 {
				t.Fatalf("MemberCount after Close = %d, want 0", got)
			}
			if got := rs.List(); len(got) != 0 {
				t.Fatalf("List after Close = %v, want empty", got)
			}
		})
	}

	t.Run("Close during JoinAttempt returns ErrRoomNotFound", func(t *testing.T) {
		rs := NewRooms()
		rs.EmptyTimeout = time.Hour
		room, err := rs.Create(2, false)
		if err != nil {
			t.Fatal(err)
		}
		h := &blockingJoinAttemptHandler{
			entered: make(chan struct{}),
			proceed: make(chan struct{}),
		}
		room.SetHandler(h)

		joinErrCh := make(chan error, 1)
		go func() {
			_, err := rs.JoinWithMeta(room.ID(), 7, "acct-7", nil)
			joinErrCh <- err
		}()

		<-h.entered
		if !rs.Close(room.ID(), LeaveKicked) {
			t.Fatal("Close = false, want true")
		}
		close(h.proceed)

		if err := <-joinErrCh; !errors.Is(err, ErrRoomNotFound) {
			t.Fatalf("JoinWithMeta closed during JoinAttempt = %v, want ErrRoomNotFound", err)
		}
		if got := h.joined.Load(); got != 0 {
			t.Fatalf("Joined called %d times, want 0", got)
		}
		if got := room.Members(); len(got) != 0 {
			t.Fatalf("closed room members = %v, want empty", got)
		}
		if got := rs.MemberCount(); got != 0 {
			t.Fatalf("MemberCount = %d, want 0", got)
		}
	})
}
