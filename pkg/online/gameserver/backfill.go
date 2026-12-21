package gameserver

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"time"
)

var (
	// ErrInvalidBackfill reports a backfill request with invalid capacity, non-finite rating, or mismatched team layout.
	ErrInvalidBackfill = errors.New("gameserver: invalid backfill request")
	// ErrDuplicateBackfill reports a backfill request ID already waiting for players.
	ErrDuplicateBackfill = errors.New("gameserver: duplicate backfill request")
)

// BackfillTeam describes one team's current roster and aggregate rating inside
// an in-progress match requesting backfill players.
type BackfillTeam struct {
	// Players lists the current players on this team.
	Players []string
	// Rating is the sum of current players' ratings on this team. When zero and
	// len(Players) > 0, Matchmaker derives Rating from float64(len(Players))*req.Rating.
	Rating float64
}

// BackfillRequest asks a Matchmaker to place queued player tickets into vacant
// seats of an in-progress match while preserving skill windows, team balance,
// and Query attribute filters.
type BackfillRequest struct {
	// ID uniquely identifies this backfill request for cancellation and results.
	ID uint64
	// RoomID optionally identifies the running Room receiving backfilled players.
	RoomID uint64
	// Mode and Region must match candidate tickets.
	Mode, Region string
	// Rating is the match's reference skill rating; the allowed rating window
	// widens from it as the backfill request waits.
	Rating float64
	// OpenSeats is the number of vacant player slots to fill. For team matches
	// (len(Teams) > 0), zero defaults to the total vacant slots across all teams.
	OpenSeats int
	// TeamCapacity caps players per team when Teams is set. Zero defaults to
	// Matchmaker.RoomSize / len(Teams) when evenly divisible.
	TeamCapacity int
	// Teams describes each team's current players and rating total for team
	// matches. Required when Matchmaker.Teams > 1.
	Teams []BackfillTeam
	// EnqueuedAt is when backfill waiting began; zero uses the matchmaker's clock.
	EnqueuedAt time.Time
	// Deadline is when the backfill request stops waiting; zero uses TicketTTL
	// when configured on the Matchmaker.
	Deadline time.Time
	// Strings and Numbers are the match's attributes tested by candidate tickets' Queries.
	Strings map[string]string
	Numbers map[string]float64
	// Query is the conditions this match places on incoming candidate tickets; nil matches anyone.
	Query Query
}

// Expired reports whether r has reached its non-zero deadline at now.
func (r BackfillRequest) Expired(now time.Time) bool {
	return !r.Deadline.IsZero() && !now.Before(r.Deadline)
}

// BackfillAssignment reports queued tickets assigned to an open backfill request.
type BackfillAssignment struct {
	BackfillID   uint64
	RoomID       uint64
	Mode, Region string
	TicketIDs    []uint64
	Players      []string
	// TeamIndices maps TicketIDs[i] to its assigned team index when Teams is used; nil for flat matches.
	TeamIndices []int
	// Teams holds the players newly assigned to each team in this pass; nil for flat matches.
	Teams [][]string
	// RemainingSeats is the number of open seats left on this backfill request after the assignment.
	RemainingSeats int
}

// EnqueueBackfill registers an open-seat backfill request for an in-progress
// match. OpenSeats and team rosters are tracked as MatchBackfill places queued
// tickets so a room is never overfilled.
func (m *Matchmaker) EnqueueBackfill(req BackfillRequest) error {
	if m == nil || m.RoomSize <= 0 {
		return ErrInvalidBackfill
	}
	if math.IsNaN(req.Rating) || math.IsInf(req.Rating, 0) {
		return fmt.Errorf("%w: request %d has non-finite rating", ErrInvalidBackfill, req.ID)
	}
	if m.Teams < 0 || (m.Teams > 1 && m.RoomSize%m.Teams != 0) {
		return fmt.Errorf("%w: matchmaker has invalid Teams=%d for RoomSize=%d", ErrInvalidBackfill, m.Teams, m.RoomSize)
	}

	cp := copyBackfillRequest(&req)
	if len(cp.Teams) > 0 {
		if m.Teams > 1 && len(cp.Teams) != m.Teams {
			return fmt.Errorf("%w: request %d has %d teams, want %d", ErrInvalidBackfill, cp.ID, len(cp.Teams), m.Teams)
		}
		if cp.TeamCapacity <= 0 {
			if m.RoomSize%len(cp.Teams) != 0 {
				return fmt.Errorf("%w: request %d needs explicit TeamCapacity for %d teams", ErrInvalidBackfill, cp.ID, len(cp.Teams))
			}
			cp.TeamCapacity = m.RoomSize / len(cp.Teams)
		}
		totalVacant := 0
		for i := range cp.Teams {
			team := &cp.Teams[i]
			if math.IsNaN(team.Rating) || math.IsInf(team.Rating, 0) {
				return fmt.Errorf("%w: request %d team %d has non-finite rating", ErrInvalidBackfill, cp.ID, i)
			}
			if len(team.Players) > cp.TeamCapacity {
				return fmt.Errorf("%w: request %d team %d has %d players, exceeds TeamCapacity %d", ErrInvalidBackfill, cp.ID, i, len(team.Players), cp.TeamCapacity)
			}
			if team.Rating == 0 && len(team.Players) > 0 {
				team.Rating = float64(len(team.Players)) * cp.Rating
			}
			totalVacant += cp.TeamCapacity - len(team.Players)
		}
		if totalVacant <= 0 {
			return fmt.Errorf("%w: request %d has no vacant team seats", ErrInvalidBackfill, cp.ID)
		}
		if cp.OpenSeats == 0 {
			cp.OpenSeats = totalVacant
		} else if cp.OpenSeats < 0 || cp.OpenSeats > totalVacant {
			return fmt.Errorf("%w: request %d OpenSeats=%d out of range [1, %d]", ErrInvalidBackfill, cp.ID, cp.OpenSeats, totalVacant)
		}
	} else {
		if m.Teams > 1 {
			return fmt.Errorf("%w: request %d must supply %d teams", ErrInvalidBackfill, cp.ID, m.Teams)
		}
		if cp.OpenSeats <= 0 || cp.OpenSeats > m.RoomSize {
			return fmt.Errorf("%w: request %d OpenSeats=%d out of range [1, %d]", ErrInvalidBackfill, cp.ID, cp.OpenSeats, m.RoomSize)
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.backfills[cp.ID]; exists {
		return fmt.Errorf("%w: %d", ErrDuplicateBackfill, cp.ID)
	}
	if cp.EnqueuedAt.IsZero() {
		cp.EnqueuedAt = m.now()
	}
	if cp.Deadline.IsZero() && m.TicketTTL > 0 {
		cp.Deadline = cp.EnqueuedAt.Add(m.TicketTTL)
	}
	if !cp.Deadline.IsZero() {
		m.hasBackfillDeadlines = true
	}
	if m.backfills == nil {
		m.backfills = make(map[uint64]*BackfillRequest)
	}
	m.backfills[cp.ID] = &cp
	return nil
}

// CancelBackfill removes backfill request id and reports whether it was waiting.
func (m *Matchmaker) CancelBackfill(id uint64) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.backfills[id]; !ok {
		return false
	}
	delete(m.backfills, id)
	return true
}

// BackfillLen reports how many backfill requests are currently waiting for players.
func (m *Matchmaker) BackfillLen() int {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.backfills)
}

// WaitingBackfill returns copies of the active backfill requests, oldest first.
func (m *Matchmaker) WaitingBackfill() []BackfillRequest {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]BackfillRequest, 0, len(m.backfills))
	for _, r := range m.backfills {
		out = append(out, copyBackfillRequest(r))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].EnqueuedAt.Equal(out[j].EnqueuedAt) {
			return out[i].EnqueuedAt.Before(out[j].EnqueuedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// ExpireBackfill removes and returns expired backfill requests in deadline,
// enqueue time, and ID order.
func (m *Matchmaker) ExpireBackfill() []BackfillRequest {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.expireBackfillLocked(m.now())
}

func (m *Matchmaker) expireBackfillLocked(now time.Time) []BackfillRequest {
	if !m.hasBackfillDeadlines || len(m.backfills) == 0 {
		return nil
	}
	var expired []BackfillRequest
	remainingDeadlines := false
	for id, r := range m.backfills {
		if r.Expired(now) {
			expired = append(expired, copyBackfillRequest(r))
			delete(m.backfills, id)
		} else if !r.Deadline.IsZero() {
			remainingDeadlines = true
		}
	}
	m.hasBackfillDeadlines = remainingDeadlines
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

// MatchBackfill places compatible queued tickets into open seats of waiting
// backfill requests, oldest request first. Each matched ticket is removed from
// the queue atomically so it can never be assigned twice or reused by Match.
// Requests whose open seats reach zero are removed automatically; requests that
// remain partially open keep their updated remaining seats and team rosters.
func (m *Matchmaker) MatchBackfill() []BackfillAssignment {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.backfills) == 0 {
		return nil
	}
	now := m.now()
	m.expireBackfillLocked(now)
	if len(m.backfills) == 0 || len(m.queue) == 0 {
		return nil
	}
	m.expireLocked(now)
	if len(m.queue) == 0 {
		return nil
	}

	requests := make([]*BackfillRequest, 0, len(m.backfills))
	for _, r := range m.backfills {
		requests = append(requests, r)
	}
	sort.Slice(requests, func(i, j int) bool {
		if !requests[i].EnqueuedAt.Equal(requests[j].EnqueuedAt) {
			return requests[i].EnqueuedAt.Before(requests[j].EnqueuedAt)
		}
		return requests[i].ID < requests[j].ID
	})

	// Index waiting tickets by (Mode, Region), sorted oldest-first deterministically.
	groups := make(map[[2]string][]*Ticket)
	for _, t := range m.queue {
		key := [2]string{t.Mode, t.Region}
		groups[key] = append(groups[key], t)
	}
	for _, grp := range groups {
		slices.SortStableFunc(grp, func(a, b *Ticket) int {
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
	}

	var assignments []BackfillAssignment
	for _, req := range requests {
		if req.OpenSeats <= 0 {
			delete(m.backfills, req.ID)
			continue
		}
		key := [2]string{req.Mode, req.Region}
		pool := groups[key]
		if len(pool) == 0 {
			continue
		}
		reqWin := m.windowAt(now, req.EnqueuedAt)
		reqAsTicket := &Ticket{
			Mode:    req.Mode,
			Region:  req.Region,
			Rating:  req.Rating,
			Strings: req.Strings,
			Numbers: req.Numbers,
			Query:   req.Query,
		}

		// Filter compatible tickets by party size, mutual skill window, and bidirectional Query.
		candidates := make([]backfillCandidate, 0, len(pool))
		hasDistinctScores := false
		firstScore := 0.0
		for _, t := range pool {
			if _, stillQueued := m.queue[t.ID]; !stillQueued {
				continue
			}
			if len(t.Party) == 0 || len(t.Party) > req.OpenSeats {
				continue
			}
			if len(req.Teams) > 0 && len(t.Party) > req.TeamCapacity {
				continue
			}
			tWin := m.windowAt(now, t.EnqueuedAt)
			w := reqWin
			if tWin < w {
				w = tWin
			}
			if math.Abs(req.Rating-t.Rating) > w {
				continue
			}
			var rScore, tScore float64
			if len(req.Query) > 0 {
				ok, s := req.Query.matches(t)
				if !ok {
					continue
				}
				rScore = s
			}
			if len(t.Query) > 0 {
				ok, s := t.Query.matches(reqAsTicket)
				if !ok {
					continue
				}
				tScore = s
			}
			score := rScore + tScore
			if len(candidates) == 0 {
				firstScore = score
			} else if score != firstScore {
				hasDistinctScores = true
			}
			candidates = append(candidates, backfillCandidate{ticket: t, score: score})
		}
		if len(candidates) == 0 {
			continue
		}
		if hasDistinctScores {
			slices.SortStableFunc(candidates, func(a, b backfillCandidate) int {
				if a.score > b.score {
					return -1
				}
				if a.score < b.score {
					return 1
				}
				return 0
			})
		}

		// Greedily pick mutually compatible candidates that fit remaining seats and team caps.
		var chosen []*Ticket
		var chosenTeamIdx []int
		if len(req.Teams) > 0 {
			chosen, chosenTeamIdx = selectBackfillTeamCandidates(req, candidates)
		} else {
			seatsLeft := req.OpenSeats
			for _, cand := range candidates {
				t := cand.ticket
				if len(t.Party) > seatsLeft {
					continue
				}
				if len(chosen) > 0 && !acceptsRoom(t, chosen) {
					continue
				}
				chosen = append(chosen, t)
				seatsLeft -= len(t.Party)
				if seatsLeft == 0 {
					break
				}
			}
		}
		if len(chosen) == 0 {
			continue
		}

		assignment := BackfillAssignment{
			BackfillID: req.ID,
			RoomID:     req.RoomID,
			Mode:       req.Mode,
			Region:     req.Region,
			TicketIDs:  make([]uint64, len(chosen)),
		}
		if len(req.Teams) > 0 {
			assignment.TeamIndices = chosenTeamIdx
			assignment.Teams = make([][]string, len(req.Teams))
		}
		assignedPlayers := 0
		for i, t := range chosen {
			assignment.TicketIDs[i] = t.ID
			assignment.Players = append(assignment.Players, t.Party...)
			assignedPlayers += len(t.Party)
			delete(m.queue, t.ID)
			if len(req.Teams) > 0 {
				ti := chosenTeamIdx[i]
				req.Teams[ti].Players = append(req.Teams[ti].Players, t.Party...)
				req.Teams[ti].Rating += t.Rating * float64(len(t.Party))
				assignment.Teams[ti] = append(assignment.Teams[ti], t.Party...)
			}
		}
		req.OpenSeats -= assignedPlayers
		assignment.RemainingSeats = req.OpenSeats
		if req.OpenSeats <= 0 {
			delete(m.backfills, req.ID)
		}
		assignments = append(assignments, assignment)
	}
	return assignments
}

type backfillCandidate struct {
	ticket *Ticket
	score  float64
}

// selectBackfillTeamCandidates picks mutually compatible tickets that fit within
// req.OpenSeats and req.Teams' TeamCapacity while balancing team headcount and
// aggregate team rating.
func selectBackfillTeamCandidates(req *BackfillRequest, candidates []backfillCandidate) ([]*Ticket, []int) {
	teamCount := len(req.Teams)
	counts := make([]int, teamCount)
	ratings := make([]float64, teamCount)
	for i, team := range req.Teams {
		counts[i] = len(team.Players)
		ratings[i] = team.Rating
	}

	// First select a feasible subset of candidates (preserving priority order) that can fit in open seats & team caps.
	seatsLeft := req.OpenSeats
	var selected []*Ticket
	for _, cand := range candidates {
		t := cand.ticket
		if len(t.Party) > seatsLeft {
			continue
		}
		if len(selected) > 0 && !acceptsRoom(t, selected) {
			continue
		}
		trial := append(selected, t)
		if _, ok := assignBackfillPartiesToTeams(counts, ratings, req.TeamCapacity, trial); !ok {
			continue
		}
		selected = trial
		seatsLeft -= len(t.Party)
		if seatsLeft == 0 {
			break
		}
	}
	if len(selected) == 0 {
		return nil, nil
	}
	teamIdx, ok := assignBackfillPartiesToTeams(counts, ratings, req.TeamCapacity, selected)
	if !ok {
		return nil, nil
	}
	return selected, teamIdx
}

// assignBackfillPartiesToTeams assigns whole parties (largest and highest rated
// first) to the team with the fewest players (breaking ties by lowest total
// rating, then lowest team index) that still has capacity for the party.
func assignBackfillPartiesToTeams(baseCounts []int, baseRatings []float64, teamCap int, tickets []*Ticket) ([]int, bool) {
	counts := append([]int(nil), baseCounts...)
	ratings := append([]float64(nil), baseRatings...)

	type indexed struct {
		ticket *Ticket
		orig   int
	}
	order := make([]indexed, len(tickets))
	for i, t := range tickets {
		order[i] = indexed{ticket: t, orig: i}
	}
	sort.SliceStable(order, func(i, j int) bool {
		a, b := order[i].ticket, order[j].ticket
		if len(a.Party) != len(b.Party) {
			return len(a.Party) > len(b.Party)
		}
		if a.Rating != b.Rating {
			return a.Rating > b.Rating
		}
		return a.ID < b.ID
	})

	result := make([]int, len(tickets))
	for _, item := range order {
		pLen := len(item.ticket.Party)
		best := -1
		for team := range counts {
			if counts[team]+pLen > teamCap {
				continue
			}
			if best < 0 ||
				counts[team] < counts[best] ||
				(counts[team] == counts[best] && ratings[team] < ratings[best]) {
				best = team
			}
		}
		if best < 0 {
			return nil, false
		}
		counts[best] += pLen
		ratings[best] += item.ticket.Rating * float64(pLen)
		result[item.orig] = best
	}
	return result, true
}

func copyBackfillRequest(r *BackfillRequest) BackfillRequest {
	cp := *r
	if len(r.Teams) > 0 {
		cp.Teams = make([]BackfillTeam, len(r.Teams))
		for i, team := range r.Teams {
			cp.Teams[i] = BackfillTeam{
				Players: append([]string(nil), team.Players...),
				Rating:  team.Rating,
			}
		}
	} else {
		cp.Teams = nil
	}
	cp.Strings = cloneStrings(r.Strings)
	cp.Numbers = cloneNumbers(r.Numbers)
	if len(r.Query) > 0 {
		cp.Query = make(Query, len(r.Query))
		for i, term := range r.Query {
			if len(term.In) > 0 {
				term.In = append([]string(nil), term.In...)
			}
			if term.Range != nil {
				rng := *term.Range
				term.Range = &rng
			}
			cp.Query[i] = term
		}
	} else {
		cp.Query = nil
	}
	return cp
}
