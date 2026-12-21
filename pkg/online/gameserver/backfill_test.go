package gameserver_test

import (
	"errors"
	"math"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
)

func TestMatchmakerBackfillFlatAndPartialFill(t *testing.T) {
	now := time.Unix(1000, 0)
	mm := gameserver.NewMatchmaker(4)
	mm.BaseWindow = 50
	mm.WindowGrowthPerSecond = 10
	mm.MaxWindow = 200
	mm.Now = func() time.Time { return now }

	if err := mm.EnqueueBackfill(gameserver.BackfillRequest{
		ID:        10,
		RoomID:    42,
		Mode:      "ffa",
		Region:    "us-east",
		Rating:    1500,
		OpenSeats: 2,
	}); err != nil {
		t.Fatal(err)
	}

	// Ticket outside skill window is not placed yet; compatible solo fills 1 of 2 seats.
	if err := mm.Enqueue(gameserver.Ticket{ID: 1, Mode: "ffa", Region: "us-east", Rating: 1540, Party: []string{"p1"}}); err != nil {
		t.Fatal(err)
	}
	if err := mm.Enqueue(gameserver.Ticket{ID: 2, Mode: "ffa", Region: "us-east", Rating: 1620, Party: []string{"p2"}}); err != nil {
		t.Fatal(err)
	}

	got := mm.MatchBackfill()
	if len(got) != 1 {
		t.Fatalf("MatchBackfill = %d assignments, want 1", len(got))
	}
	if got[0].BackfillID != 10 || got[0].RoomID != 42 || !slices.Equal(got[0].TicketIDs, []uint64{1}) || got[0].RemainingSeats != 1 {
		t.Fatalf("unexpected assignment: %+v", got[0])
	}
	if mm.Len() != 1 || mm.BackfillLen() != 1 {
		t.Fatalf("counts after partial backfill: tickets=%d backfills=%d", mm.Len(), mm.BackfillLen())
	}

	// Advance clock by 8s: window expands from 50 to 130 so ticket 2 (diff 120) now fits.
	now = now.Add(8 * time.Second)
	got = mm.MatchBackfill()
	if len(got) != 1 || !slices.Equal(got[0].TicketIDs, []uint64{2}) || got[0].RemainingSeats != 0 {
		t.Fatalf("second backfill = %+v", got)
	}
	// Completed backfill request is removed automatically and cannot be overfilled.
	if mm.BackfillLen() != 0 || mm.Len() != 0 {
		t.Fatalf("counts after completion: tickets=%d backfills=%d", mm.Len(), mm.BackfillLen())
	}
	if err := mm.Enqueue(gameserver.Ticket{ID: 3, Mode: "ffa", Region: "us-east", Rating: 1500, Party: []string{"p3"}}); err != nil {
		t.Fatal(err)
	}
	if extra := mm.MatchBackfill(); len(extra) != 0 {
		t.Fatalf("overfill occurred: %+v", extra)
	}
}

func TestMatchmakerBackfillTeamBalanceAndSizeCaps(t *testing.T) {
	now := time.Unix(2000, 0)
	mm := gameserver.NewMatchmaker(6)
	mm.Teams = 2
	mm.BaseWindow = 200
	mm.Now = func() time.Time { return now }

	// 3v3 match: Team 0 has 2 players (rating sum 3000), Team 1 has 1 player (rating 1400).
	// Total open seats: 1 on Team 0, 2 on Team 1 (= 3).
	if err := mm.EnqueueBackfill(gameserver.BackfillRequest{
		ID:     1,
		RoomID: 7,
		Mode:   "3v3",
		Region: "eu",
		Rating: 1500,
		Teams: []gameserver.BackfillTeam{
			{Players: []string{"a1", "a2"}, Rating: 3000},
			{Players: []string{"b1"}, Rating: 1400},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Enqueue a 2-player party (must go to Team 1 since Team 0 only has 1 seat) and a 1-player ticket (goes to Team 0).
	if err := mm.Enqueue(gameserver.Ticket{ID: 10, Mode: "3v3", Region: "eu", Rating: 1520, Party: []string{"duo1", "duo2"}}); err != nil {
		t.Fatal(err)
	}
	if err := mm.Enqueue(gameserver.Ticket{ID: 11, Mode: "3v3", Region: "eu", Rating: 1480, Party: []string{"solo1"}}); err != nil {
		t.Fatal(err)
	}

	got := mm.MatchBackfill()
	if len(got) != 1 {
		t.Fatalf("assignments = %d, want 1", len(got))
	}
	a := got[0]
	if a.RemainingSeats != 0 {
		t.Fatalf("RemainingSeats = %d, want 0", a.RemainingSeats)
	}
	if !slices.Equal(a.Teams[0], []string{"solo1"}) {
		t.Fatalf("Team 0 backfill = %v, want [solo1]", a.Teams[0])
	}
	if !slices.Equal(a.Teams[1], []string{"duo1", "duo2"}) {
		t.Fatalf("Team 1 backfill = %v, want [duo1 duo2]", a.Teams[1])
	}

	// Verify skill-balanced placement when both teams have equal headcount (1v1 in 2v2).
	mm2 := gameserver.NewMatchmaker(4)
	mm2.Teams = 2
	mm2.BaseWindow = 300
	mm2.Now = func() time.Time { return now }
	if err := mm2.EnqueueBackfill(gameserver.BackfillRequest{
		ID:     2,
		Mode:   "2v2",
		Region: "eu",
		Rating: 1500,
		Teams: []gameserver.BackfillTeam{
			{Players: []string{"high"}, Rating: 1600},
			{Players: []string{"low"}, Rating: 1400},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := mm2.Enqueue(gameserver.Ticket{ID: 20, Mode: "2v2", Region: "eu", Rating: 1650, Party: []string{"strong"}}); err != nil {
		t.Fatal(err)
	}
	if err := mm2.Enqueue(gameserver.Ticket{ID: 21, Mode: "2v2", Region: "eu", Rating: 1350, Party: []string{"weak"}}); err != nil {
		t.Fatal(err)
	}
	got2 := mm2.MatchBackfill()
	if len(got2) != 1 {
		t.Fatalf("2v2 backfill = %+v", got2)
	}
	// Stronger incoming player pairs with lower-rated Team 1; weaker pairs with higher-rated Team 0.
	if !slices.Equal(got2[0].Teams[1], []string{"strong"}) || !slices.Equal(got2[0].Teams[0], []string{"weak"}) {
		t.Fatalf("team balance failed: teams=%v", got2[0].Teams)
	}
}

func TestMatchmakerBackfillQueryFiltersAndNoDoubleAssign(t *testing.T) {
	now := time.Unix(3000, 0)
	mm := gameserver.NewMatchmaker(4)
	mm.BaseWindow = 100
	mm.Now = func() time.Time { return now }

	// Backfill requires input=controller, forbids role=bot, prefers map=dust.
	if err := mm.EnqueueBackfill(gameserver.BackfillRequest{
		ID:        1,
		Mode:      "ranked",
		Region:    "na",
		Rating:    1500,
		OpenSeats: 1,
		Strings:   map[string]string{"map": "dust", "crossplay": "on"},
		Numbers:   map[string]float64{"ping": 30},
		Query: gameserver.Query{
			{Kind: gameserver.Must, Field: "input", In: []string{"controller"}},
			{Kind: gameserver.MustNot, Field: "role", In: []string{"bot"}},
			{Kind: gameserver.Should, Field: "pref_map", In: []string{"dust"}, Boost: 5},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Second backfill competes for the same queue to prove tickets are never double-assigned.
	if err := mm.EnqueueBackfill(gameserver.BackfillRequest{
		ID:        2,
		Mode:      "ranked",
		Region:    "na",
		Rating:    1500,
		OpenSeats: 1,
		Strings:   map[string]string{"map": "dust", "crossplay": "on"},
		Numbers:   map[string]float64{"ping": 30},
	}); err != nil {
		t.Fatal(err)
	}

	// Ticket 1: fails Must (mouse).
	_ = mm.Enqueue(gameserver.Ticket{ID: 1, Mode: "ranked", Region: "na", Rating: 1500, Party: []string{"p1"}, Strings: map[string]string{"input": "mouse"}})
	// Ticket 2: fails MustNot (bot).
	_ = mm.Enqueue(gameserver.Ticket{ID: 2, Mode: "ranked", Region: "na", Rating: 1500, Party: []string{"p2"}, Strings: map[string]string{"input": "controller", "role": "bot"}})
	// Ticket 3: passes match query, but its own Query rejects ping > 20.
	_ = mm.Enqueue(gameserver.Ticket{
		ID: 3, Mode: "ranked", Region: "na", Rating: 1500, Party: []string{"p3"},
		Strings: map[string]string{"input": "controller"},
		Query:   gameserver.Query{{Kind: gameserver.Must, Field: "ping", Range: &gameserver.NumericRange{Min: 0, Max: 20}}},
	})
	// Ticket 4: matches without Should boost.
	_ = mm.Enqueue(gameserver.Ticket{ID: 4, Mode: "ranked", Region: "na", Rating: 1500, Party: []string{"p4"}, Strings: map[string]string{"input": "controller", "pref_map": "oasis"}})
	// Ticket 5: matches WITH Should boost -> must be picked by request 1 ahead of ticket 4.
	_ = mm.Enqueue(gameserver.Ticket{ID: 5, Mode: "ranked", Region: "na", Rating: 1500, Party: []string{"p5"}, Strings: map[string]string{"input": "controller", "pref_map": "dust"}})

	assignments := mm.MatchBackfill()
	if len(assignments) != 2 {
		t.Fatalf("assignments = %d, want 2: %+v", len(assignments), assignments)
	}
	if !slices.Equal(assignments[0].TicketIDs, []uint64{5}) {
		t.Fatalf("request 1 picked %v, want [5] (Should boost)", assignments[0].TicketIDs)
	}
	// Request 2 cannot reuse ticket 5; it takes oldest compatible ticket (ticket 1, since request 2 has no query).
	if slices.Contains(assignments[1].TicketIDs, uint64(5)) {
		t.Fatalf("ticket 5 double-assigned: %+v", assignments)
	}
	// Subsequent Match() cannot see assigned tickets either.
	for _, w := range mm.Waiting() {
		if w.ID == 5 || w.ID == assignments[1].TicketIDs[0] {
			t.Fatalf("assigned ticket %d still in queue", w.ID)
		}
	}
}

func TestMatchmakerBackfillValidationCancelExpiryAndRace(t *testing.T) {
	now := time.Unix(4000, 0)
	mm := gameserver.NewMatchmaker(4)
	mm.TicketTTL = 10 * time.Second
	mm.Now = func() time.Time { return now }

	if err := mm.EnqueueBackfill(gameserver.BackfillRequest{ID: 1, Rating: math.NaN(), OpenSeats: 1}); !errors.Is(err, gameserver.ErrInvalidBackfill) {
		t.Fatalf("NaN rating = %v, want ErrInvalidBackfill", err)
	}
	if err := mm.EnqueueBackfill(gameserver.BackfillRequest{ID: 1, Rating: 1500, OpenSeats: 0}); !errors.Is(err, gameserver.ErrInvalidBackfill) {
		t.Fatalf("0 open seats = %v, want ErrInvalidBackfill", err)
	}
	if err := mm.EnqueueBackfill(gameserver.BackfillRequest{ID: 1, Rating: 1500, OpenSeats: 5}); !errors.Is(err, gameserver.ErrInvalidBackfill) {
		t.Fatalf("OpenSeats > RoomSize = %v, want ErrInvalidBackfill", err)
	}
	if err := mm.EnqueueBackfill(gameserver.BackfillRequest{ID: 1, Rating: 1500, OpenSeats: 2}); err != nil {
		t.Fatal(err)
	}
	if err := mm.EnqueueBackfill(gameserver.BackfillRequest{ID: 1, Rating: 1500, OpenSeats: 1}); !errors.Is(err, gameserver.ErrDuplicateBackfill) {
		t.Fatalf("duplicate backfill = %v, want ErrDuplicateBackfill", err)
	}
	if !mm.CancelBackfill(1) || mm.CancelBackfill(1) {
		t.Fatal("CancelBackfill return values unexpected")
	}

	// Expiry respects TicketTTL.
	if err := mm.EnqueueBackfill(gameserver.BackfillRequest{ID: 2, Rating: 1500, OpenSeats: 1}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(11 * time.Second)
	expired := mm.ExpireBackfill()
	if len(expired) != 1 || expired[0].ID != 2 {
		t.Fatalf("ExpireBackfill = %+v, want [2]", expired)
	}

	// Concurrent stress test under -race: no ticket is ever assigned twice across MatchBackfill and Match.
	mmRace := gameserver.NewMatchmaker(4)
	mmRace.BaseWindow = 500
	var mu sync.Mutex
	assigned := make(map[uint64]int)
	var wg sync.WaitGroup
	for i := range 40 {
		_ = mmRace.Enqueue(gameserver.Ticket{ID: uint64(i + 1), Mode: "m", Region: "r", Rating: 1500, Party: []string{"p"}})
	}
	for b := range 5 {
		_ = mmRace.EnqueueBackfill(gameserver.BackfillRequest{ID: uint64(b + 1), Mode: "m", Region: "r", Rating: 1500, OpenSeats: 3})
	}
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				for _, a := range mmRace.MatchBackfill() {
					mu.Lock()
					for _, id := range a.TicketIDs {
						assigned[id]++
					}
					mu.Unlock()
				}
				for _, m := range mmRace.Match() {
					mu.Lock()
					for _, id := range m.TicketIDs {
						assigned[id]++
					}
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	for id, count := range assigned {
		if count != 1 {
			t.Fatalf("ticket %d assigned %d times, want 1", id, count)
		}
	}
}

func TestMatchmakerBackfillMutualTicketConflictAndOpenSeatsCap(t *testing.T) {
	now := time.Unix(5000, 0)
	mm := gameserver.NewMatchmaker(4)
	mm.BaseWindow = 100
	mm.Now = func() time.Time { return now }

	if err := mm.EnqueueBackfill(gameserver.BackfillRequest{
		ID:        1,
		Mode:      "arena",
		Region:    "ap",
		Rating:    1500,
		OpenSeats: 2,
	}); err != nil {
		t.Fatal(err)
	}

	// Two tickets both match the room, but ticket 2 forbids platform=mobile which ticket 1 has.
	_ = mm.Enqueue(gameserver.Ticket{
		ID: 1, Mode: "arena", Region: "ap", Rating: 1500, Party: []string{"m1"},
		Strings: map[string]string{"platform": "mobile"},
	})
	_ = mm.Enqueue(gameserver.Ticket{
		ID: 2, Mode: "arena", Region: "ap", Rating: 1500, Party: []string{"pc1"},
		Strings: map[string]string{"platform": "pc"},
		Query:   gameserver.Query{{Kind: gameserver.MustNot, Field: "platform", In: []string{"mobile"}}},
	})
	_ = mm.Enqueue(gameserver.Ticket{
		ID: 3, Mode: "arena", Region: "ap", Rating: 1500, Party: []string{"m2"},
		Strings: map[string]string{"platform": "mobile"},
	})

	got := mm.MatchBackfill()
	if len(got) != 1 || !slices.Equal(got[0].TicketIDs, []uint64{1, 3}) {
		t.Fatalf("mutual query filter backfill = %+v, want tickets [1 3]", got)
	}
}

func TestMatchmakerBackfillReviewRegressions(t *testing.T) {
	now := time.Unix(6000, 0)

	// 1. 2-player party must NOT be split across two teams with 1 open seat each (OpenSeats=2).
	mmTeam := gameserver.NewMatchmaker(4)
	mmTeam.Teams = 2
	mmTeam.BaseWindow = 200
	mmTeam.Now = func() time.Time { return now }
	if err := mmTeam.EnqueueBackfill(gameserver.BackfillRequest{
		ID:     1,
		Mode:   "2v2",
		Region: "na",
		Rating: 1500,
		Teams: []gameserver.BackfillTeam{
			{Players: []string{"a1"}, Rating: 1500},
			{Players: []string{"b1"}, Rating: 1500},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := mmTeam.Enqueue(gameserver.Ticket{ID: 1, Mode: "2v2", Region: "na", Rating: 1500, Party: []string{"duo1", "duo2"}}); err != nil {
		t.Fatal(err)
	}
	if got := mmTeam.MatchBackfill(); len(got) != 0 {
		t.Fatalf("2-player party was split across 1-seat teams: %+v", got)
	}
	if mmTeam.Len() != 1 || mmTeam.BackfillLen() != 1 {
		t.Fatalf("party/backfill unexpectedly consumed: tickets=%d backfills=%d", mmTeam.Len(), mmTeam.BackfillLen())
	}

	// 2. MatchBackfill expires stale backfill requests even when m.queue is empty.
	mmExp := gameserver.NewMatchmaker(4)
	mmExp.TicketTTL = 5 * time.Second
	mmExp.Now = func() time.Time { return now }
	if err := mmExp.EnqueueBackfill(gameserver.BackfillRequest{ID: 1, Mode: "ffa", Region: "na", Rating: 1500, OpenSeats: 1}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(6 * time.Second)
	if got := mmExp.MatchBackfill(); len(got) != 0 {
		t.Fatalf("expected no assignments, got %+v", got)
	}
	if mmExp.BackfillLen() != 0 {
		t.Fatalf("expired backfill was not pruned when ticket queue was empty: BackfillLen=%d", mmExp.BackfillLen())
	}

	// 3. Query Term.In and Term.Range deep-copy isolation.
	mmQuery := gameserver.NewMatchmaker(4)
	mmQuery.BaseWindow = 100
	mmQuery.Now = func() time.Time { return now }
	inVals := []string{"pc"}
	pingRange := &gameserver.NumericRange{Min: 0, Max: 50}
	if err := mmQuery.EnqueueBackfill(gameserver.BackfillRequest{
		ID:        1,
		Mode:      "ffa",
		Region:    "eu",
		Rating:    1500,
		OpenSeats: 1,
		Query: gameserver.Query{
			{Kind: gameserver.Must, Field: "platform", In: inVals},
			{Kind: gameserver.Must, Field: "ping", Range: pingRange},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Mutate caller's Term.In and Term.Range after EnqueueBackfill.
	inVals[0] = "console"
	pingRange.Max = 1
	_ = mmQuery.Enqueue(gameserver.Ticket{
		ID: 10, Mode: "ffa", Region: "eu", Rating: 1500, Party: []string{"p1"},
		Strings: map[string]string{"platform": "pc"},
		Numbers: map[string]float64{"ping": 25},
	})
	gotQ := mmQuery.MatchBackfill()
	if len(gotQ) != 1 || !slices.Equal(gotQ[0].TicketIDs, []uint64{10}) {
		t.Fatalf("Query mutation leaked into backfill request: got %+v", gotQ)
	}

	// 4. Deterministic tie-breaking across multiple backfill requests with equal EnqueuedAt (ascending ID).
	mmTie := gameserver.NewMatchmaker(4)
	mmTie.BaseWindow = 100
	mmTie.Now = func() time.Time { return now }
	for _, id := range []uint64{30, 10, 20} {
		if err := mmTie.EnqueueBackfill(gameserver.BackfillRequest{
			ID: id, Mode: "ffa", Region: "eu", Rating: 1500, OpenSeats: 1, EnqueuedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
	_ = mmTie.Enqueue(gameserver.Ticket{ID: 1, Mode: "ffa", Region: "eu", Rating: 1500, Party: []string{"first"}, EnqueuedAt: now})
	_ = mmTie.Enqueue(gameserver.Ticket{ID: 2, Mode: "ffa", Region: "eu", Rating: 1500, Party: []string{"second"}, EnqueuedAt: now})
	gotTie := mmTie.MatchBackfill()
	if len(gotTie) != 2 || gotTie[0].BackfillID != 10 || gotTie[1].BackfillID != 20 {
		t.Fatalf("backfill tie-breaking order = %+v, want BackfillIDs [10, 20]", gotTie)
	}
}
