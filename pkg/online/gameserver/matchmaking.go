package gameserver

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"sync"
	"time"
)

var (
	// ErrInvalidTicket reports a ticket with no player, a NaN rating, a party larger than one team, a non-positive room size, or a Teams count that does not divide the room size.
	ErrInvalidTicket = errors.New("gameserver: invalid matchmaking ticket")
	// ErrDuplicateTicket reports a ticket ID already waiting in the queue.
	ErrDuplicateTicket = errors.New("gameserver: duplicate matchmaking ticket")
)

// TermKind is how a Term affects a match: Must and MustNot filter candidates, Should ranks them.
type TermKind uint8

const (
	// Must requires the term to hold.
	Must TermKind = iota
	// MustNot requires the term not to hold.
	MustNot
	// Should adds the term's Boost to the match's score when it holds.
	Should
)

// NumericRange is the inclusive range from Min to Max that a ticket's number must fall in.
type NumericRange struct{ Min, Max float64 }

// Term is one condition of a Query on a ticket's attribute Field: the string attribute is one of In, or the number attribute falls in Range. Kind decides whether the condition must hold, must not hold, or adds Boost (1 when Boost is zero) to the match's score when it holds.
type Term struct {
	Kind  TermKind
	Field string
	In    []string
	Range *NumericRange
	Boost float64
}

// Query is the conditions a ticket places on the tickets it matches; every Must term must hold and no MustNot term may, and Should terms rank the candidates.
type Query []Term

func (q Query) matches(t *Ticket) (bool, float64) {
	score := 0.0
	for i := range q {
		term := &q[i]
		if term.Field == "" {
			continue
		}
		ok := false
		if len(term.In) > 0 && len(t.Strings) > 0 {
			if v, exists := t.Strings[term.Field]; exists {
				for _, want := range term.In {
					if v == want {
						ok = true
						break
					}
				}
			}
		}
		if term.Range != nil && len(t.Numbers) > 0 {
			if n, exists := t.Numbers[term.Field]; exists {
				ok = n >= term.Range.Min && n <= term.Range.Max
			}
		}
		switch term.Kind {
		case Must:
			if !ok {
				return false, 0
			}
		case MustNot:
			if ok {
				return false, 0
			}
		case Should:
			if ok {
				if term.Boost > 0 {
					score += term.Boost
				} else {
					score++
				}
			}
		}
	}
	return true, score
}

func (q Query) hasShould() bool {
	for i := range q {
		if q[i].Kind == Should && q[i].Field != "" {
			return true
		}
	}
	return false
}

// Ticket is one matchmaking request. A party stays together in a room.
type Ticket struct {
	// ID identifies the ticket for cancellation and in a Match.
	ID uint64
	// Mode and Region group tickets that may meet.
	Mode, Region string
	// Rating is the party's skill rating; the window widens from it as the
	// ticket waits.
	Rating float64
	// Party lists the players in the ticket. It must hold at least one player
	// and is placed whole or not at all.
	Party []string
	// EnqueuedAt is when the ticket started waiting; zero uses the time it was
	// enqueued.
	EnqueuedAt time.Time
	// Deadline is when the ticket stops waiting. A zero deadline never expires, unless the matchmaker's TicketTTL sets one at Enqueue.
	Deadline time.Time
	// Strings and Numbers are the ticket's attributes that other tickets' queries test. Enqueue copies them.
	Strings map[string]string
	Numbers map[string]float64
	// Query is the conditions this ticket places on the tickets it meets; nil matches anyone.
	Query Query
	// MinCount, MaxCount and CountMultiple bound the number of players in a room this ticket anchors: at least MinCount, at most MaxCount and a multiple of CountMultiple. Zero means RoomSize, RoomSize and 1.
	MinCount, MaxCount, CountMultiple int
}

// Matchup is a set of tickets assigned to one room.
type Matchup struct {
	Mode, Region string
	TicketIDs    []uint64
	Players      []string
	// Teams contains the deterministic team split when Matchmaker.Teams > 1.
	Teams [][]string
}

// Rule chooses matches from a group of tickets that share a mode and region.
// window reports a ticket's current skill window at the rule's time. The
// default rule fills rooms with parties whose ratings fit; a game can replace
// it for custom matching.
type Rule func(tickets []*Ticket, roomSize int, window func(*Ticket) float64) []Matchup

// Matchmaker queues tickets per mode and region and groups them into rooms.
// The zero value is not ready; construct one with NewMatchmaker.
type Matchmaker struct {
	// RoomSize is how many players one match seats.
	RoomSize int
	// BaseWindow is the initial allowed rating difference (default 100).
	BaseWindow float64
	// WindowGrowthPerSecond widens the window per second waited (default 10).
	WindowGrowthPerSecond float64
	// MaxWindow caps the widened window when positive.
	MaxWindow float64
	// Now is the clock used for waiting time; nil uses time.Now.
	Now func() time.Time
	// Teams is the number of balanced teams. Zero or one keeps a flat match.
	Teams int
	// TicketTTL sets a deadline for tickets whose Deadline is zero. Zero disables expiry.
	TicketTTL time.Duration
	// Rule replaces the default matching rule when set.
	Rule                 Rule
	queue                map[uint64]*Ticket
	hasDeadlines         bool
	backfills            map[uint64]*BackfillRequest
	hasBackfillDeadlines bool
	mu                   sync.Mutex
}

// NewMatchmaker returns a matchmaker for rooms of roomSize players.
func NewMatchmaker(roomSize int) *Matchmaker {
	return &Matchmaker{
		RoomSize:              roomSize,
		BaseWindow:            100,
		WindowGrowthPerSecond: 10,
		queue:                 make(map[uint64]*Ticket),
	}
}

// Len reports how many tickets are waiting.
func (m *Matchmaker) Len() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.queue)
}

// Enqueue adds a ticket, defaulting its EnqueuedAt to the matchmaker's clock.
func (m *Matchmaker) Enqueue(t Ticket) error {
	if m == nil || m.RoomSize <= 0 {
		return ErrInvalidTicket
	}
	if len(t.Party) == 0 {
		return fmt.Errorf("%w: ticket %d has no players", ErrInvalidTicket, t.ID)
	}
	if m.Teams < 0 || (m.Teams > 1 && m.RoomSize%m.Teams != 0) || (m.Teams > 1 && len(t.Party) > m.RoomSize/m.Teams) {
		return fmt.Errorf("%w: ticket %d does not fit %d teams", ErrInvalidTicket, t.ID, m.Teams)
	}
	if t.Rating != t.Rating { // NaN can never enter a window
		return fmt.Errorf("%w: ticket %d has a NaN rating", ErrInvalidTicket, t.ID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.queue[t.ID]; ok {
		return fmt.Errorf("%w: %d", ErrDuplicateTicket, t.ID)
	}
	if t.EnqueuedAt.IsZero() {
		t.EnqueuedAt = m.now()
	}
	if t.Deadline.IsZero() && m.TicketTTL > 0 {
		t.Deadline = t.EnqueuedAt.Add(m.TicketTTL)
	}
	if !t.Deadline.IsZero() {
		m.hasDeadlines = true
	}
	if m.queue == nil {
		m.queue = make(map[uint64]*Ticket)
	}
	cp := t
	cp.Party = append([]string(nil), t.Party...)
	cp.Strings = cloneStrings(t.Strings)
	cp.Numbers = cloneNumbers(t.Numbers)
	if len(t.Query) > 0 {
		cp.Query = append(Query(nil), t.Query...)
	} else {
		cp.Query = nil
	}
	m.queue[t.ID] = &cp
	return nil
}

// Expired reports whether t has reached its non-zero deadline at now.
func (t Ticket) Expired(now time.Time) bool {
	return !t.Deadline.IsZero() && !now.Before(t.Deadline)
}

// Expire removes and returns expired tickets in deadline, enqueue time and ID order.
func (m *Matchmaker) Expire() []Ticket {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.expireLocked(m.now())
}

// expireLocked removes and returns the tickets expired at now; m.mu must be held.
func (m *Matchmaker) expireLocked(now time.Time) []Ticket {
	if !m.hasDeadlines || len(m.queue) == 0 {
		return nil
	}
	var expired []Ticket
	remainingDeadlines := false
	for id, t := range m.queue {
		if t.Expired(now) {
			expired = append(expired, copyTicket(t))
			delete(m.queue, id)
		} else if !t.Deadline.IsZero() {
			remainingDeadlines = true
		}
	}
	m.hasDeadlines = remainingDeadlines
	if len(expired) > 1 {
		sort.Slice(expired, func(i, j int) bool {
			if !expired[i].Deadline.Equal(expired[j].Deadline) {
				return expired[i].Deadline.Before(expired[j].Deadline)
			}
			if !expired[i].EnqueuedAt.Equal(expired[j].EnqueuedAt) {
				return expired[i].EnqueuedAt.Before(expired[j].EnqueuedAt)
			}
			return expired[i].ID < expired[j].ID
		})
	}
	return expired
}

// Cancel removes ticket id and reports whether it was waiting.
func (m *Matchmaker) Cancel(id uint64) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.queue[id]; !ok {
		return false
	}
	delete(m.queue, id)
	return true
}

// Waiting returns copies of the queued tickets, oldest first.
func (m *Matchmaker) Waiting() []Ticket {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Ticket, 0, len(m.queue))
	for _, t := range m.queue {
		out = append(out, copyTicket(t))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].EnqueuedAt.Equal(out[j].EnqueuedAt) {
			return out[i].EnqueuedAt.Before(out[j].EnqueuedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Match forms rooms from the waiting tickets, removes their tickets and returns the matches. Tickets that cannot fill a room stay queued, and expired tickets are removed first. With Teams above one, a room the rule returns that cannot be split into Teams teams of RoomSize/Teams players with every party whole is not formed, and its tickets stay queued.
func (m *Matchmaker) Match() []Matchup {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.queue) == 0 {
		return nil
	}
	now := m.now()
	m.expireLocked(now)
	window := func(t *Ticket) float64 {
		return m.windowAt(now, t.EnqueuedAt)
	}

	groups := make(map[[2]string][]*Ticket)
	var order [][2]string
	for _, t := range m.queue {
		key := [2]string{t.Mode, t.Region}
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], t)
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i][0] != order[j][0] {
			return order[i][0] < order[j][0]
		}
		return order[i][1] < order[j][1]
	})

	var out []Matchup
	for _, key := range order {
		group := groups[key]
		rule := m.Rule
		if rule == nil {
			rule = defaultRule
			if m.Teams > 1 {
				teams, teamSize := m.Teams, m.RoomSize/m.Teams
				rule = func(tickets []*Ticket, roomSize int, window func(*Ticket) float64) []Matchup {
					return fillRooms(tickets, roomSize, window, func(room []*Ticket) bool {
						_, ok := splitTicketTeams(room, teams, teamSize)
						return ok
					})
				}
			}
		}
		rooms := rule(group, m.RoomSize, window)
		var byID map[uint64]*Ticket
		if m.Teams > 1 && len(rooms) > 0 {
			byID = make(map[uint64]*Ticket, len(group))
			for _, ticket := range group {
				byID[ticket.ID] = ticket
			}
		}
		for _, room := range rooms {
			if m.Teams > 1 {
				selected := make([]*Ticket, 0, len(room.TicketIDs))
				for _, id := range room.TicketIDs {
					if ticket := byID[id]; ticket != nil {
						selected = append(selected, ticket)
					}
				}
				teams, ok := splitTicketTeams(selected, m.Teams, m.RoomSize/m.Teams)
				if !ok {
					continue
				}
				room.Teams = teams
			}
			out = append(out, room)
			for _, id := range room.TicketIDs {
				delete(m.queue, id)
			}
		}
	}
	return out
}

// copyTicket returns a copy of t that shares no slice or map with it.
func copyTicket(t *Ticket) Ticket {
	cp := *t
	cp.Party = append([]string(nil), t.Party...)
	cp.Strings = cloneStrings(t.Strings)
	cp.Numbers = cloneNumbers(t.Numbers)
	cp.Query = append(Query(nil), t.Query...)
	return cp
}

func cloneStrings(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
func cloneNumbers(in map[string]float64) map[string]float64 {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]float64, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
func ticketCounts(t *Ticket, roomSize int) (minCount, maxCount, multiple int) {
	minCount = t.MinCount
	maxCount = t.MaxCount
	multiple = t.CountMultiple
	if minCount <= 0 {
		minCount = roomSize
	}
	if maxCount <= 0 {
		maxCount = roomSize
	}
	if multiple <= 0 {
		multiple = 1
	}
	if maxCount < minCount {
		maxCount = minCount
	}
	return
}

// acceptsRoom reports whether t and every ticket already in room satisfy each other's Must and MustNot terms, so a match holds no pair where one refuses the other. The rating window stays measured from the room's oldest ticket.
func acceptsRoom(t *Ticket, room []*Ticket) bool {
	hasTQ := len(t.Query) > 0
	for _, other := range room {
		if hasTQ {
			if ok, _ := t.Query.matches(other); !ok {
				return false
			}
		}
		if len(other.Query) > 0 {
			if ok, _ := other.Query.matches(t); !ok {
				return false
			}
		}
	}
	return true
}

// defaultRule fills rooms oldest-first, adding whole parties whose ratings fit within both the oldest ticket's current window and their own.
func defaultRule(tickets []*Ticket, roomSize int, window func(*Ticket) float64) []Matchup {
	return fillRooms(tickets, roomSize, window, nil)
}

// fillRooms is defaultRule with an optional fits check: a candidate party joins a room only when fits, if set, accepts the room with it, so a team match never takes a party its teams cannot hold.
func fillRooms(tickets []*Ticket, roomSize int, window func(*Ticket) float64, fits func([]*Ticket) bool) []Matchup {
	n := len(tickets)
	if roomSize <= 0 || n == 0 {
		return nil
	}
	remaining := append([]*Ticket(nil), tickets...)
	slices.SortStableFunc(remaining, func(a, b *Ticket) int {
		if !a.EnqueuedAt.Equal(b.EnqueuedAt) {
			if a.EnqueuedAt.Before(b.EnqueuedAt) {
				return -1
			}
			return 1
		}
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})

	// Precompute skill windows and query presence once per ticket.
	windows := make([]float64, n)
	anyShould := false
	anyQuery := false
	for i, t := range remaining {
		windows[i] = window(t)
		if len(t.Query) > 0 {
			anyQuery = true
			if !anyShould && t.Query.hasShould() {
				anyShould = true
			}
		}
	}

	// Intrusive doubly-linked list of active indices avoids O(n) slice compaction per formed room.
	prevIdx := make([]int, n)
	nextIdx := make([]int, n)
	for i := range n {
		prevIdx[i] = i - 1
		nextIdx[i] = i + 1
	}
	nextIdx[n-1] = -1
	head := 0

	unlink := func(idx int) {
		p := prevIdx[idx]
		nx := nextIdx[idx]
		if p >= 0 {
			nextIdx[p] = nx
		} else {
			head = nx
		}
		if nx >= 0 {
			prevIdx[nx] = p
		}
	}

	type candidate struct {
		index int
		score float64
	}
	var candidates []candidate
	var matches []Matchup
	if n >= roomSize {
		matches = make([]Matchup, 0, n/roomSize)
	}
	capHint := min(roomSize, n)
	chosen := make([]int, 0, capHint)
	room := make([]*Ticket, 0, capHint)

	for cur := head; cur != -1; {
		anchor := remaining[cur]
		minCount, maxCount, multiple := ticketCounts(anchor, roomSize)
		if len(anchor.Party) == 0 || len(anchor.Party) > maxCount || minCount > maxCount {
			cur = nextIdx[cur]
			continue
		}
		chosen = append(chosen[:0], cur)
		room = append(room[:0], anchor)
		count := len(anchor.Party)
		anchorWin := windows[cur]
		anchorRating := anchor.Rating
		anchorHasQ := len(anchor.Query) > 0

		if !anyShould {
			// Without Should terms every compatible candidate has score 0, so scanning in enqueue order
			// and stopping as soon as maxCount is reached is exact and O(roomSize) in the common case.
			if count < maxCount {
				for j := nextIdx[cur]; j != -1; j = nextIdx[j] {
					t := remaining[j]
					partyLen := len(t.Party)
					if partyLen == 0 || count+partyLen > maxCount {
						continue
					}
					w := anchorWin
					if windows[j] < w {
						w = windows[j]
					}
					if math.Abs(anchorRating-t.Rating) > w {
						continue
					}
					if anchorHasQ {
						if ok, _ := anchor.Query.matches(t); !ok {
							continue
						}
					}
					if len(t.Query) > 0 {
						if ok, _ := t.Query.matches(anchor); !ok {
							continue
						}
					}
					if anyQuery && len(room) > 1 && !acceptsRoom(t, room[1:]) {
						continue
					}
					if fits != nil && !fits(append(room, t)) {
						continue
					}
					chosen = append(chosen, j)
					room = append(room, t)
					count += partyLen
					if count == maxCount {
						break
					}
				}
			}
		} else {
			candidates = candidates[:0]
			hasDistinctScores := false
			firstScore := 0.0
			for j := nextIdx[cur]; j != -1; j = nextIdx[j] {
				t := remaining[j]
				if len(t.Party) == 0 || count+len(t.Party) > maxCount {
					continue
				}
				w := anchorWin
				if windows[j] < w {
					w = windows[j]
				}
				if math.Abs(anchorRating-t.Rating) > w {
					continue
				}
				var aScore, bScore float64
				if anchorHasQ {
					ok, s := anchor.Query.matches(t)
					if !ok {
						continue
					}
					aScore = s
				}
				if len(t.Query) > 0 {
					ok, s := t.Query.matches(anchor)
					if !ok {
						continue
					}
					bScore = s
				}
				score := aScore + bScore
				if len(candidates) == 0 {
					firstScore = score
				} else if score != firstScore {
					hasDistinctScores = true
				}
				candidates = append(candidates, candidate{index: j, score: score})
			}
			if hasDistinctScores {
				slices.SortStableFunc(candidates, func(a, b candidate) int {
					if a.score > b.score {
						return -1
					}
					if a.score < b.score {
						return 1
					}
					return 0
				})
			}
			for _, cand := range candidates {
				t := remaining[cand.index]
				if count+len(t.Party) > maxCount {
					continue
				}
				if anyQuery && len(room) > 1 && !acceptsRoom(t, room[1:]) {
					continue
				}
				if fits != nil && !fits(append(room, t)) {
					continue
				}
				chosen = append(chosen, cand.index)
				room = append(room, t)
				count += len(t.Party)
				if count == maxCount {
					break
				}
			}
		}

		if count < minCount || count > maxCount || count%multiple != 0 {
			cur = nextIdx[cur]
			continue
		}
		matches = append(matches, combineMatchup(room, count))
		prev := prevIdx[cur]
		for _, idx := range chosen {
			unlink(idx)
		}
		if prev >= 0 {
			cur = nextIdx[prev]
		} else {
			cur = head
		}
	}
	return matches
}

func combineMatchup(room []*Ticket, totalPlayers int) Matchup {
	ticketIDs := make([]uint64, len(room))
	players := make([]string, 0, totalPlayers)
	for i, t := range room {
		ticketIDs[i] = t.ID
		players = append(players, t.Party...)
	}
	return Matchup{
		Mode:      room[0].Mode,
		Region:    room[0].Region,
		TicketIDs: ticketIDs,
		Players:   players,
	}
}

// splitTicketTeams assigns whole parties, largest and highest rated first, to the team with the lowest rating total that still has room, and reports false when a party fits in no team.
func splitTicketTeams(tickets []*Ticket, teamCount, teamSize int) ([][]string, bool) {
	if teamCount <= 1 || teamSize <= 0 {
		return nil, false
	}
	type party struct {
		ticket *Ticket
		index  int
	}
	parties := make([]party, len(tickets))
	for i, ticket := range tickets {
		parties[i] = party{ticket: ticket, index: i}
	}
	sort.SliceStable(parties, func(i, j int) bool {
		a, b := parties[i].ticket, parties[j].ticket
		if len(a.Party) != len(b.Party) {
			return len(a.Party) > len(b.Party)
		}
		if a.Rating != b.Rating {
			return a.Rating > b.Rating
		}
		return a.ID < b.ID
	})
	teams := make([][]string, teamCount)
	ratings := make([]float64, teamCount)
	counts := make([]int, teamCount)
	for _, p := range parties {
		best := -1
		for team := 0; team < teamCount; team++ {
			if counts[team]+len(p.ticket.Party) > teamSize {
				continue
			}
			if best < 0 || ratings[team] < ratings[best] || (ratings[team] == ratings[best] && counts[team] < counts[best]) {
				best = team
			}
		}
		if best < 0 {
			return nil, false
		}
		teams[best] = append(teams[best], p.ticket.Party...)
		counts[best] += len(p.ticket.Party)
		ratings[best] += p.ticket.Rating
	}
	return teams, true
}

func (m *Matchmaker) windowAt(now, enqueuedAt time.Time) float64 {
	wait := now.Sub(enqueuedAt).Seconds()
	if wait < 0 {
		wait = 0
	}
	w := m.BaseWindow + m.WindowGrowthPerSecond*wait
	if w < 0 {
		w = 0
	}
	if m.MaxWindow > 0 && w > m.MaxWindow {
		w = m.MaxWindow
	}
	return w
}

func (m *Matchmaker) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}
