package social

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver"
	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
)

// Default limits and timeouts for PartyService.
const (
	// DefaultPartyMaxSize is the default member capacity used when Create receives maxSize < 1.
	DefaultPartyMaxSize = 4
	// DefaultMaxPartySize is the upper bound on a party's MaxSize when PartyOptions.MaxPartySize is zero.
	DefaultMaxPartySize = 64
	// DefaultMaxPartyRequests is the cap on pending join requests for a closed party.
	DefaultMaxPartyRequests = 64
	// DefaultMaxPartyInvites is the cap on pending invites held by one party.
	DefaultMaxPartyInvites = 64
	// MaxPartyLabelBytes is the maximum length of Party.Label in bytes.
	MaxPartyLabelBytes = 128
	// MaxPartyDataBytes is the maximum length of a SendData payload in bytes.
	MaxPartyDataBytes = 2048
	// DefaultPartyInviteTTL is how long a party invitation stays valid when PartyOptions.InviteTTL is zero.
	DefaultPartyInviteTTL = 5 * time.Minute
	// DefaultLeaderGracePeriod is how long a disconnected member or leader keeps its slot before handover/removal.
	DefaultLeaderGracePeriod = 15 * time.Second
	// DefaultPartyRPCTimeout bounds cross-replica Bus requests when ctx has no earlier deadline.
	DefaultPartyRPCTimeout = 5 * time.Second
	// DefaultMaxPartiesPerAccount caps how many parties on one replica an account may belong to when it calls Create.
	DefaultMaxPartiesPerAccount = 8
)

const (
	busKindPartyRPC   = "party_rpc"
	busKindPartyReply = "party_reply"
	maxPartiesPerNode = 100_000
)

// PartyJoinResult reports how Join handled a join call.
type PartyJoinResult string

const (
	// PartyJoined means the account joined the party immediately (open party or valid invite).
	PartyJoined PartyJoinResult = "joined"
	// PartyRequested means the party was closed and a join request was recorded for the leader.
	PartyRequested PartyJoinResult = "requested"
	// PartyUnchanged means the account was already a member or already had a pending join request.
	PartyUnchanged PartyJoinResult = "unchanged"
)

// PartyMatchmaker enqueues and cancels matchmaking tickets on behalf of parties.
// *gameserver.Matchmaker satisfies this interface directly.
type PartyMatchmaker interface {
	Enqueue(t gameserver.Ticket) error
	Cancel(id uint64) bool
}

// PartyFriendChecker checks blocks and friendships for party invites and joins.
// *social.Service satisfies this interface directly; use GraphPartyFriends for *social.Graph.
type PartyFriendChecker interface {
	Blocked(ctx context.Context, a, b string) (bool, error)
	AreFriends(ctx context.Context, a, b string) (bool, error)
}

type graphFriendAdapter struct {
	g *Graph
}

// GraphPartyFriends adapts a *Graph to PartyFriendChecker.
func GraphPartyFriends(g *Graph) PartyFriendChecker {
	if g == nil {
		return nil
	}
	return graphFriendAdapter{g: g}
}

func (a graphFriendAdapter) Blocked(_ context.Context, x, y string) (bool, error) {
	return a.g.Blocked(x, y), nil
}

func (a graphFriendAdapter) AreFriends(_ context.Context, x, y string) (bool, error) {
	for _, e := range a.g.Friends(x, StateFriend) {
		if e.Other == y {
			return true, nil
		}
	}
	return false, nil
}

// PartyNotifier receives party notifications when PartyOptions.Realtime is nil.
type PartyNotifier interface {
	NotifyPartyEvent(ctx context.Context, n realtime.Notification)
}

// PartyNotifierFunc adapts a function to PartyNotifier.
type PartyNotifierFunc func(ctx context.Context, n realtime.Notification)

// NotifyPartyEvent calls fn(ctx, n).
func (fn PartyNotifierFunc) NotifyPartyEvent(ctx context.Context, n realtime.Notification) {
	fn(ctx, n)
}

// QueueProperties holds optional matchmaking attributes, rating, query terms,
// and count constraints (#1689) supplied when a party leader calls Queue.
type QueueProperties struct {
	Rating        float64            `json:"rating,omitempty"`
	Deadline      time.Time          `json:"deadline,omitempty"`
	Strings       map[string]string  `json:"strings,omitempty"`
	Numbers       map[string]float64 `json:"numbers,omitempty"`
	Query         gameserver.Query   `json:"query,omitempty"`
	MinCount      int                `json:"minCount,omitempty"`
	MaxCount      int                `json:"maxCount,omitempty"`
	CountMultiple int                `json:"countMultiple,omitempty"`
}

// PartyMatch describes a completed matchmaking placement or seat reservations
// (#1691) delivered to every member of a queued party.
type PartyMatch struct {
	PartyID      string                                  `json:"partyId,omitempty"`
	TicketID     uint64                                  `json:"ticketId"`
	Mode         string                                  `json:"mode,omitempty"`
	Region       string                                  `json:"region,omitempty"`
	Matchup      *gameserver.Matchup                     `json:"matchup,omitempty"`
	Server       string                                  `json:"server,omitempty"`
	Room         uint64                                  `json:"room,omitempty"`
	Reservations map[string]gameserver.SignedReservation `json:"reservations,omitempty"`
}

// PartyInvitePayload is the JSON notification content for realtime.CodePartyInvite.
type PartyInvitePayload struct {
	PartyID     string    `json:"partyId"`
	Inviter     string    `json:"inviter"`
	Label       string    `json:"label,omitempty"`
	Open        bool      `json:"open"`
	MaxSize     int       `json:"maxSize"`
	MemberCount int       `json:"memberCount"`
	Expires     time.Time `json:"expires,omitempty"`
}

// PartyJoinRequestPayload is the JSON notification content for realtime.CodePartyJoinRequest.
type PartyJoinRequestPayload struct {
	PartyID string `json:"partyId"`
	Account string `json:"account"`
}

// PartyUpdatePayload is the JSON notification content for realtime.CodePartyUpdated and CodePartyJoinAccepted.
type PartyUpdatePayload struct {
	Party  Party  `json:"party"`
	Reason string `json:"reason"`
	Actor  string `json:"actor,omitempty"`
	Target string `json:"target,omitempty"`
}

// PartyClosedPayload is the JSON notification content for realtime.CodePartyClosed.
type PartyClosedPayload struct {
	PartyID string `json:"partyId"`
	Reason  string `json:"reason"`
	Actor   string `json:"actor,omitempty"`
}

// PartyMatchPayload is the JSON notification content pushed to each party member
// for realtime.CodePartyMatchFound. Reservation is scoped to the receiving member.
type PartyMatchPayload struct {
	PartyID     string                        `json:"partyId"`
	TicketID    uint64                        `json:"ticketId"`
	Mode        string                        `json:"mode,omitempty"`
	Region      string                        `json:"region,omitempty"`
	Matchup     *gameserver.Matchup           `json:"matchup,omitempty"`
	Server      string                        `json:"server,omitempty"`
	Room        uint64                        `json:"room,omitempty"`
	Reservation *gameserver.SignedReservation `json:"reservation,omitempty"`
}

// PartyDataPayload is the JSON notification content for realtime.CodePartyData.
type PartyDataPayload struct {
	PartyID string `json:"partyId"`
	Sender  string `json:"sender"`
	Opcode  int    `json:"opcode"`
	Payload []byte `json:"payload,omitempty"`
}

// PartySocketJoinResult is the ack payload returned over WebSocket for action "join".
type PartySocketJoinResult struct {
	Party  *Party          `json:"party"`
	Result PartyJoinResult `json:"result"`
}

// PartySocketLeaveResult is the ack payload returned over WebSocket for action "leave".
type PartySocketLeaveResult struct {
	Party *Party `json:"party"`
}

// PartyOptions configures a PartyService.
type PartyOptions struct {
	// Realtime wires PartyService into the realtime WebSocket service for live
	// notifications, socket "party" commands, online/offline disconnect tracking,
	// and cross-replica Bus routing.
	Realtime *realtime.Service

	// Bus overrides Realtime.Bus() for cross-replica routing, or provides a Bus
	// when Realtime is nil.
	Bus realtime.Bus

	// Notifier receives party notifications when Realtime is nil (or alongside
	// Realtime). Optional.
	Notifier PartyNotifier

	// Friends checks block and mutual friend relations (#1677).
	Friends PartyFriendChecker

	// Matchmaker enqueues and cancels matchmaking tickets for parties.
	Matchmaker PartyMatchmaker

	// MaxPartySize caps MaxSize passed to Create (0 uses DefaultMaxPartySize).
	MaxPartySize int

	// MaxPendingRequests caps pending join requests per closed party (0 uses DefaultMaxPartyRequests).
	MaxPendingRequests int

	// MaxPendingInvites caps pending invites per party (0 uses DefaultMaxPartyInvites).
	MaxPendingInvites int

	// MaxPartiesPerAccount caps how many of this replica's parties an account may already belong to when it calls Create, so one account cannot fill the replica's party table (0 uses DefaultMaxPartiesPerAccount).
	MaxPartiesPerAccount int

	// InviteTTL sets how long party invites stay valid (0 uses DefaultPartyInviteTTL; < 0 disables expiry).
	InviteTTL time.Duration

	// InviteRateLimit caps outgoing party invites per account (zero uses 20/1m; negative limit disables).
	InviteRateLimit RateLimitConfig

	// DataRateLimit caps SendData messages per (party, sender) (zero uses 20/10s; negative limit disables).
	DataRateLimit RateLimitConfig

	// MaxDataBytes caps SendData payload size (0 uses MaxPartyDataBytes).
	MaxDataBytes int

	// LeaderGracePeriod sets how long a disconnected member or leader keeps its
	// slot before automatic removal and oldest-member leader handover (0 uses
	// DefaultLeaderGracePeriod; < 0 disables automatic disconnect timeout).
	LeaderGracePeriod time.Duration

	// RequireFriendToInvite restricts Invite to mutual friends when Friends is configured.
	RequireFriendToInvite bool

	// RPCTimeout bounds cross-replica Bus requests when ctx has no earlier deadline (0 uses DefaultPartyRPCTimeout).
	RPCTimeout time.Duration

	// PersistentInvites stores CodePartyInvite notifications persistently in Realtime.
	PersistentInvites bool

	// NextTicketID optionally overrides ticket ID generation.
	NextTicketID func() uint64

	// Now supplies the clock for timestamps, invite expiry, and rate limits (nil uses time.Now).
	Now func() time.Time
}

type partyInvite struct {
	inviter string
	expires time.Time
}

type partyRecord struct {
	party   *Party
	invites map[string]partyInvite
}

type graceKey struct {
	partyID string
	account string
}

type graceTimerEntry struct {
	gen   uint64
	at    time.Time
	timer *time.Timer
}

// PartyService manages ephemeral parties with invites, join requests, leader
// handover, matchmaking queueing, rate-limited party data relay, and
// cross-process routing over realtime.Bus. It is safe for concurrent use.
type PartyService struct {
	nodeID       string
	nodeTicketHi uint64

	rt       *realtime.Service
	bus      realtime.Bus
	notifier PartyNotifier
	friends  PartyFriendChecker
	mm       PartyMatchmaker

	maxPartySize          int
	maxRequests           int
	maxInvites            int
	maxPerAccount         int
	inviteTTL             time.Duration
	maxDataBytes          int
	leaderGrace           time.Duration
	requireFriendToInvite bool
	rpcTimeout            time.Duration
	persistentInvites     bool
	nextTicketFn          func() uint64
	now                   func() time.Time

	inviteLim *inviteLimiter
	dataLim   *inviteLimiter

	partySeq  atomic.Uint64
	ticketSeq atomic.Uint64
	rpcSeq    atomic.Uint64
	graceSeq  atomic.Uint64

	mu            sync.Mutex
	closed        bool
	parties       map[string]*partyRecord
	byTicket      map[uint64]string
	memberParties map[string]map[string]struct{}
	graceTimers   map[graceKey]*graceTimerEntry

	pendingMu  sync.Mutex
	rpcClosed  bool // guarded by pendingMu; set by Close before it drains pendingRPC
	pendingRPC map[string]chan partyBusReply

	busCancel     func()
	handlerCancel func()
	statusCancel  func()

	baseCtx    context.Context
	baseCancel context.CancelFunc
	closeOnce  sync.Once
	wg         sync.WaitGroup
}

// NewPartyService constructs a PartyService from opts and wires any configured
// realtime.Service socket handler, status listener, and cross-replica Bus.
func NewPartyService(opts PartyOptions) (*PartyService, error) {
	if opts.MaxPartySize < 0 || opts.MaxPendingRequests < 0 || opts.MaxPendingInvites < 0 || opts.MaxPartiesPerAccount < 0 || opts.MaxDataBytes < 0 || opts.RPCTimeout < 0 {
		return nil, ErrPartyInvalid
	}
	maxPartySize := opts.MaxPartySize
	if maxPartySize == 0 {
		maxPartySize = DefaultMaxPartySize
	}
	maxRequests := opts.MaxPendingRequests
	if maxRequests == 0 {
		maxRequests = DefaultMaxPartyRequests
	}
	maxInvites := opts.MaxPendingInvites
	if maxInvites == 0 {
		maxInvites = DefaultMaxPartyInvites
	}
	maxPerAccount := opts.MaxPartiesPerAccount
	if maxPerAccount == 0 {
		maxPerAccount = DefaultMaxPartiesPerAccount
	}
	inviteTTL := opts.InviteTTL
	if inviteTTL == 0 {
		inviteTTL = DefaultPartyInviteTTL
	}
	maxDataBytes := opts.MaxDataBytes
	if maxDataBytes == 0 {
		maxDataBytes = MaxPartyDataBytes
	}
	if maxDataBytes > MaxPartyDataBytes {
		return nil, ErrPartyInvalid
	}
	leaderGrace := opts.LeaderGracePeriod
	if leaderGrace == 0 {
		leaderGrace = DefaultLeaderGracePeriod
	}
	rpcTimeout := opts.RPCTimeout
	if rpcTimeout == 0 {
		rpcTimeout = DefaultPartyRPCTimeout
	}

	inviteLim, err := buildPartyLimiter(opts.InviteRateLimit, 20, time.Minute)
	if err != nil {
		return nil, err
	}
	dataLim, err := buildPartyLimiter(opts.DataRateLimit, 20, 10*time.Second)
	if err != nil {
		return nil, err
	}

	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	bus := opts.Bus
	if bus == nil && opts.Realtime != nil {
		bus = opts.Realtime.Bus()
	}

	var nodeID string
	if opts.Realtime != nil {
		nodeID = opts.Realtime.NodeID()
	}
	if nodeID == "" {
		var rnd [8]byte
		_, _ = rand.Read(rnd[:])
		nodeID = hex.EncodeToString(rnd[:])
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(nodeID))
	hi := uint64(h.Sum32())
	if hi == 0 {
		hi = 1
	}

	baseCtx, baseCancel := context.WithCancel(context.Background())

	s := &PartyService{
		nodeID:                nodeID,
		nodeTicketHi:          hi << 32,
		rt:                    opts.Realtime,
		bus:                   bus,
		notifier:              opts.Notifier,
		friends:               opts.Friends,
		mm:                    opts.Matchmaker,
		maxPartySize:          maxPartySize,
		maxRequests:           maxRequests,
		maxInvites:            maxInvites,
		maxPerAccount:         maxPerAccount,
		inviteTTL:             inviteTTL,
		maxDataBytes:          maxDataBytes,
		leaderGrace:           leaderGrace,
		requireFriendToInvite: opts.RequireFriendToInvite,
		rpcTimeout:            rpcTimeout,
		persistentInvites:     opts.PersistentInvites,
		nextTicketFn:          opts.NextTicketID,
		now:                   nowFn,
		inviteLim:             inviteLim,
		dataLim:               dataLim,
		parties:               make(map[string]*partyRecord),
		byTicket:              make(map[uint64]string),
		memberParties:         make(map[string]map[string]struct{}),
		graceTimers:           make(map[graceKey]*graceTimerEntry),
		pendingRPC:            make(map[string]chan partyBusReply),
		baseCtx:               baseCtx,
		baseCancel:            baseCancel,
	}

	if bus != nil {
		cancel, err := bus.Subscribe(context.Background(), s.handleBusEvent)
		if err != nil {
			baseCancel()
			return nil, fmt.Errorf("social: subscribe party bus: %w", err)
		}
		s.busCancel = cancel
	}
	if opts.Realtime != nil {
		unreg, err := opts.Realtime.RegisterHandler(realtime.TypeParty, s.handleSocketMessage)
		if err != nil {
			s.Close()
			return nil, fmt.Errorf("social: register party socket handler: %w", err)
		}
		s.handlerCancel = unreg
		s.statusCancel = opts.Realtime.AddStatusListener(s.handleStatusEvent)
	}

	return s, nil
}

func buildPartyLimiter(cfg RateLimitConfig, defLimit int, defWindow time.Duration) (*inviteLimiter, error) {
	if cfg.Limit < 0 {
		return nil, nil
	}
	if cfg.IsZero() {
		return newInviteLimiter(defLimit, defWindow), nil
	}
	if cfg.Limit <= 0 || time.Duration(cfg.Window) <= 0 {
		return nil, ErrPartyInvalid
	}
	return newInviteLimiter(cfg.Limit, time.Duration(cfg.Window)), nil
}

// NodeID returns this PartyService instance's unique replica identifier.
func (s *PartyService) NodeID() string { return s.nodeID }

// Close unregisters realtime handlers, unsubscribes from the Bus, stops
// pending disconnect grace timers, and waits for in-flight workers to exit.
func (s *PartyService) Close() error {
	s.closeOnce.Do(func() {
		if s.handlerCancel != nil {
			s.handlerCancel()
		}
		if s.statusCancel != nil {
			s.statusCancel()
		}
		if s.busCancel != nil {
			s.busCancel()
		}
		s.baseCancel()

		s.mu.Lock()
		s.closed = true
		for k, entry := range s.graceTimers {
			if entry.timer != nil {
				entry.timer.Stop()
			}
			delete(s.graceTimers, k)
		}
		s.mu.Unlock()

		s.pendingMu.Lock()
		s.rpcClosed = true
		for id, ch := range s.pendingRPC {
			ch <- partyBusReply{RequestID: id, ErrorCode: "unavailable", ErrorMsg: ErrPartyUnavailable.Error()}
			delete(s.pendingRPC, id)
		}
		s.pendingMu.Unlock()

		s.wg.Wait()
	})
	return nil
}

// Create opens a new ephemeral party led by leader on this replica, holding at
// most maxSize members (DefaultPartyMaxSize when < 1) with an optional label.
func (s *PartyService) Create(ctx context.Context, leader string, maxSize int, open bool, label string) (*Party, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validAccount(leader) {
		return nil, ErrInvalidAccount
	}
	if !validPartyLabel(label) {
		return nil, ErrPartyInvalid
	}
	if maxSize < 1 {
		maxSize = DefaultPartyMaxSize
	}
	if maxSize > s.maxPartySize {
		return nil, ErrPartyInvalid
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrPartyUnavailable
	}
	if len(s.parties) >= maxPartiesPerNode || len(s.memberParties[leader]) >= s.maxPerAccount {
		return nil, ErrPartyFull
	}
	seq := s.partySeq.Add(1)
	id := "p_" + s.nodeID + "_" + stringID(seq)
	p := &Party{
		ID:      id,
		Leader:  leader,
		Open:    open,
		MaxSize: maxSize,
		Members: []PartyMember{{ID: leader, Joined: seq}},
		Label:   label,
	}
	s.parties[id] = &partyRecord{
		party:   p,
		invites: make(map[string]partyInvite),
	}
	s.trackMemberLocked(id, leader)
	cp := clone(p)
	return &cp, nil
}

// Get returns a snapshot copy of partyID, routing to the owning replica over
// Bus if necessary.
func (s *PartyService) Get(ctx context.Context, partyID string) (*Party, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if partyID == "" {
		return nil, ErrPartyNotFound
	}
	if owner, ok := parsePartyOwner(partyID); ok && owner != s.nodeID {
		rep, err := s.callRemote(ctx, owner, partyBusRequest{Op: "get", PartyID: partyID})
		if err != nil {
			return nil, err
		}
		return rep.Party, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	rec := s.parties[partyID]
	if rec == nil {
		return nil, ErrPartyNotFound
	}
	cp := clone(rec.party)
	return &cp, nil
}

// Join admits member to partyID when open or when member holds a valid invite,
// or records a pending join request and notifies the leader when closed.
// Admitting a new member cancels any pending matchmaking ticket.
func (s *PartyService) Join(ctx context.Context, partyID, member string) (*Party, PartyJoinResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if !validAccount(member) {
		return nil, "", ErrInvalidAccount
	}
	if partyID == "" {
		return nil, "", ErrPartyNotFound
	}
	if owner, ok := parsePartyOwner(partyID); ok && owner != s.nodeID {
		rep, err := s.callRemote(ctx, owner, partyBusRequest{Op: "join", PartyID: partyID, Actor: member})
		if err != nil {
			return nil, "", err
		}
		return rep.Party, rep.JoinResult, nil
	}

	if err := s.checkPartyBlocks(ctx, partyID, member); err != nil {
		return nil, "", err
	}

	var cancelTicket uint64
	var notifs []realtime.Notification
	var outParty *Party
	var result PartyJoinResult

	now := s.now()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, "", ErrPartyUnavailable
	}
	rec := s.parties[partyID]
	if rec == nil {
		s.mu.Unlock()
		return nil, "", ErrPartyNotFound
	}
	s.pruneInvitesLocked(rec, now)

	if hasMember(rec.party, member) {
		cp := clone(rec.party)
		s.mu.Unlock()
		return &cp, PartyUnchanged, nil
	}

	_, invited := rec.invites[member]
	if rec.party.Open || invited {
		if len(rec.party.Members) >= rec.party.MaxSize {
			s.mu.Unlock()
			return nil, "", ErrPartyFull
		}
		delete(rec.invites, member)
		rec.party.Requests = removeString(rec.party.Requests, member)
		cancelTicket = s.clearPendingLocked(rec.party)
		seq := s.partySeq.Add(1)
		rec.party.Members = append(rec.party.Members, PartyMember{ID: member, Joined: seq})
		s.trackMemberLocked(partyID, member)
		cp := clone(rec.party)
		outParty = &cp
		result = PartyJoined
		notifs = s.memberNotificationsLocked(rec.party, realtime.CodePartyUpdated, member, PartyUpdatePayload{
			Party:  cp,
			Reason: "joined",
			Actor:  member,
			Target: member,
		}, "")
		s.mu.Unlock()
	} else {
		if slices.Contains(rec.party.Requests, member) {
			cp := clone(rec.party)
			s.mu.Unlock()
			return &cp, PartyUnchanged, nil
		}
		if len(rec.party.Requests) >= s.maxRequests {
			s.mu.Unlock()
			return nil, "", ErrPartyFull
		}
		rec.party.Requests = append(rec.party.Requests, member)
		cp := clone(rec.party)
		outParty = &cp
		result = PartyRequested
		payload, _ := json.Marshal(PartyJoinRequestPayload{PartyID: partyID, Account: member})
		notifs = []realtime.Notification{{
			To:      rec.party.Leader,
			Code:    realtime.CodePartyJoinRequest,
			Subject: partyID,
			Sender:  member,
			Content: payload,
			Created: now,
		}}
		s.mu.Unlock()
	}

	if cancelTicket != 0 && s.mm != nil {
		s.mm.Cancel(cancelTicket)
	}
	s.sendNotifications(ctx, notifs)
	return outParty, result, nil
}

// Accept admits target to partyID. Either the party leader calls Accept to
// approve target's pending join request on a closed party, or an invited player
// calls Accept with actor == target to accept their own party invitation.
func (s *PartyService) Accept(ctx context.Context, partyID, actor, target string) (*Party, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validAccount(actor) || !validAccount(target) {
		return nil, ErrInvalidAccount
	}
	if partyID == "" {
		return nil, ErrPartyNotFound
	}
	if owner, ok := parsePartyOwner(partyID); ok && owner != s.nodeID {
		rep, err := s.callRemote(ctx, owner, partyBusRequest{Op: "accept", PartyID: partyID, Actor: actor, Target: target})
		if err != nil {
			return nil, err
		}
		return rep.Party, nil
	}

	if err := s.checkPartyBlocks(ctx, partyID, target); err != nil {
		return nil, err
	}

	var cancelTicket uint64
	var notifs []realtime.Notification
	var outParty *Party

	now := s.now()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrPartyUnavailable
	}
	rec := s.parties[partyID]
	if rec == nil {
		s.mu.Unlock()
		return nil, ErrPartyNotFound
	}
	s.pruneInvitesLocked(rec, now)

	isLeader := rec.party.Leader == actor
	if !isLeader && actor != target {
		s.mu.Unlock()
		return nil, ErrPartyPermission
	}

	if hasMember(rec.party, target) {
		cp := clone(rec.party)
		s.mu.Unlock()
		return &cp, nil
	}

	_, hasInvite := rec.invites[target]
	hasReq := slices.Contains(rec.party.Requests, target)
	var approvedRequest bool
	switch {
	case isLeader && hasReq:
		approvedRequest = true
	case actor == target && hasInvite:
		// Invitee accepting their own invite.
	case isLeader && !hasReq:
		s.mu.Unlock()
		return nil, ErrNotFound
	default:
		s.mu.Unlock()
		return nil, ErrPartyPermission
	}

	if len(rec.party.Members) >= rec.party.MaxSize {
		s.mu.Unlock()
		return nil, ErrPartyFull
	}

	delete(rec.invites, target)
	rec.party.Requests = removeString(rec.party.Requests, target)
	cancelTicket = s.clearPendingLocked(rec.party)
	seq := s.partySeq.Add(1)
	rec.party.Members = append(rec.party.Members, PartyMember{ID: target, Joined: seq})
	s.trackMemberLocked(partyID, target)
	cp := clone(rec.party)
	outParty = &cp

	if approvedRequest {
		accPayload, _ := json.Marshal(PartyUpdatePayload{
			Party:  cp,
			Reason: "accepted",
			Actor:  actor,
			Target: target,
		})
		notifs = append(notifs, realtime.Notification{
			To:      target,
			Code:    realtime.CodePartyJoinAccepted,
			Subject: partyID,
			Sender:  actor,
			Content: accPayload,
			Created: now,
		})
	}
	exclude := ""
	if approvedRequest {
		exclude = target
	}
	notifs = append(notifs, s.memberNotificationsLocked(rec.party, realtime.CodePartyUpdated, actor, PartyUpdatePayload{
		Party:  cp,
		Reason: "accepted",
		Actor:  actor,
		Target: target,
	}, exclude)...)
	s.mu.Unlock()

	if cancelTicket != 0 && s.mm != nil {
		s.mm.Cancel(cancelTicket)
	}
	s.sendNotifications(ctx, notifs)
	return outParty, nil
}

// Decline removes a pending join request (when called by the leader) or a
// pending invitation (when called by actor == target).
func (s *PartyService) Decline(ctx context.Context, partyID, actor, target string) (*Party, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validAccount(actor) || !validAccount(target) {
		return nil, ErrInvalidAccount
	}
	if partyID == "" {
		return nil, ErrPartyNotFound
	}
	if owner, ok := parsePartyOwner(partyID); ok && owner != s.nodeID {
		rep, err := s.callRemote(ctx, owner, partyBusRequest{Op: "decline", PartyID: partyID, Actor: actor, Target: target})
		if err != nil {
			return nil, err
		}
		return rep.Party, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrPartyUnavailable
	}
	rec := s.parties[partyID]
	if rec == nil {
		return nil, ErrPartyNotFound
	}
	if rec.party.Leader == actor {
		rec.party.Requests = removeString(rec.party.Requests, target)
		cp := clone(rec.party)
		return &cp, nil
	}
	if actor == target {
		delete(rec.invites, target)
		cp := clone(rec.party)
		return &cp, nil
	}
	return nil, ErrPartyPermission
}

// Invite sends a party invitation notification from inviter to invitee.
// Closed parties restrict invitations to the leader; open parties allow any
// current member to invite. Blocks (and mutual friendship when
// RequireFriendToInvite is enabled) are checked via PartyOptions.Friends.
func (s *PartyService) Invite(ctx context.Context, partyID, inviter, invitee string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validatePair(inviter, invitee); err != nil {
		return err
	}
	if partyID == "" {
		return ErrPartyNotFound
	}
	if owner, ok := parsePartyOwner(partyID); ok && owner != s.nodeID {
		_, err := s.callRemote(ctx, owner, partyBusRequest{Op: "invite", PartyID: partyID, Actor: inviter, Target: invitee})
		return err
	}

	now := s.now()
	var reserved uint64
	if s.inviteLim != nil {
		id, ok := s.inviteLim.reserve(inviter, now)
		if !ok {
			return ErrRateLimited
		}
		reserved = id
	}
	refund := true
	defer func() {
		if refund && reserved != 0 && s.inviteLim != nil {
			s.inviteLim.refund(inviter, reserved)
		}
	}()

	if s.friends != nil {
		blocked, err := s.friends.Blocked(ctx, inviter, invitee)
		if err != nil {
			return err
		}
		if blocked {
			return ErrBlocked
		}
		if s.requireFriendToInvite {
			ok, err := s.friends.AreFriends(ctx, inviter, invitee)
			if err != nil {
				return err
			}
			if !ok {
				return ErrPartyPermission
			}
		}
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrPartyUnavailable
	}
	rec := s.parties[partyID]
	if rec == nil {
		s.mu.Unlock()
		return ErrPartyNotFound
	}
	s.pruneInvitesLocked(rec, now)
	if !hasMember(rec.party, inviter) {
		s.mu.Unlock()
		return ErrPartyPermission
	}
	if !rec.party.Open && rec.party.Leader != inviter {
		s.mu.Unlock()
		return ErrPartyPermission
	}
	if hasMember(rec.party, invitee) {
		s.mu.Unlock()
		return ErrPartyAlreadyMember
	}
	if len(rec.party.Members) >= rec.party.MaxSize {
		s.mu.Unlock()
		return ErrPartyFull
	}
	if _, exists := rec.invites[invitee]; !exists && len(rec.invites) >= s.maxInvites {
		s.mu.Unlock()
		return ErrPartyFull
	}

	var exp time.Time
	if s.inviteTTL > 0 {
		exp = now.Add(s.inviteTTL)
	}
	rec.invites[invitee] = partyInvite{inviter: inviter, expires: exp}
	payload, _ := json.Marshal(PartyInvitePayload{
		PartyID:     partyID,
		Inviter:     inviter,
		Label:       rec.party.Label,
		Open:        rec.party.Open,
		MaxSize:     rec.party.MaxSize,
		MemberCount: len(rec.party.Members),
		Expires:     exp,
	})
	s.mu.Unlock()

	refund = false
	s.sendNotifications(ctx, []realtime.Notification{{
		To:         invitee,
		Code:       realtime.CodePartyInvite,
		Subject:    partyID,
		Sender:     inviter,
		Content:    payload,
		Persistent: s.persistentInvites,
		Created:    now,
	}})
	return nil
}

// Leave removes member from partyID, cancelling any pending matchmaking ticket,
// handing leadership deterministically to the oldest remaining member when the
// leader leaves, and disbanding the party when the last member leaves (returning nil).
func (s *PartyService) Leave(ctx context.Context, partyID, member string) (*Party, error) {
	p, _, err := s.leave(ctx, partyID, member)
	return p, err
}

func (s *PartyService) leave(ctx context.Context, partyID, member string) (*Party, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if !validAccount(member) {
		return nil, false, ErrInvalidAccount
	}
	if partyID == "" {
		return nil, false, ErrPartyNotFound
	}
	if owner, ok := parsePartyOwner(partyID); ok && owner != s.nodeID {
		rep, err := s.callRemote(ctx, owner, partyBusRequest{Op: "leave", PartyID: partyID, Actor: member})
		if err != nil {
			return nil, false, err
		}
		return rep.Party, rep.Left, nil
	}
	return s.removeMember(ctx, partyID, member, "left", member)
}

// Kick removes target from partyID when called by the party leader, cancelling
// any pending matchmaking ticket and notifying both target and remaining members.
func (s *PartyService) Kick(ctx context.Context, partyID, actor, target string) (*Party, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validAccount(actor) || !validAccount(target) || actor == target {
		if actor == target && validAccount(actor) {
			return nil, ErrPartyPermission
		}
		return nil, ErrInvalidAccount
	}
	if partyID == "" {
		return nil, ErrPartyNotFound
	}
	if owner, ok := parsePartyOwner(partyID); ok && owner != s.nodeID {
		rep, err := s.callRemote(ctx, owner, partyBusRequest{Op: "kick", PartyID: partyID, Actor: actor, Target: target})
		if err != nil {
			return nil, err
		}
		return rep.Party, nil
	}

	var cancelTicket uint64
	var notifs []realtime.Notification
	var outParty *Party

	now := s.now()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrPartyUnavailable
	}
	rec := s.parties[partyID]
	if rec == nil {
		s.mu.Unlock()
		return nil, ErrPartyNotFound
	}
	if rec.party.Leader != actor {
		s.mu.Unlock()
		return nil, ErrPartyPermission
	}
	idx := memberIndex(rec.party, target)
	if idx < 0 {
		s.mu.Unlock()
		return nil, ErrNotFound
	}
	rec.party.Members = append(rec.party.Members[:idx], rec.party.Members[idx+1:]...)
	s.untrackMemberLocked(partyID, target)
	s.cancelGraceLocked(partyID, target)
	cancelTicket = s.clearPendingLocked(rec.party)
	cp := clone(rec.party)
	outParty = &cp

	closedPayload, _ := json.Marshal(PartyClosedPayload{PartyID: partyID, Reason: "kicked", Actor: actor})
	notifs = append(notifs, realtime.Notification{
		To:      target,
		Code:    realtime.CodePartyClosed,
		Subject: partyID,
		Sender:  actor,
		Content: closedPayload,
		Created: now,
	})
	notifs = append(notifs, s.memberNotificationsLocked(rec.party, realtime.CodePartyUpdated, actor, PartyUpdatePayload{
		Party:  cp,
		Reason: "kicked",
		Actor:  actor,
		Target: target,
	}, "")...)
	s.mu.Unlock()

	if cancelTicket != 0 && s.mm != nil {
		s.mm.Cancel(cancelTicket)
	}
	s.sendNotifications(ctx, notifs)
	return outParty, nil
}

// Promote transfers leadership of partyID to target when called by the leader.
func (s *PartyService) Promote(ctx context.Context, partyID, actor, target string) (*Party, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validAccount(actor) || !validAccount(target) {
		return nil, ErrInvalidAccount
	}
	if partyID == "" {
		return nil, ErrPartyNotFound
	}
	if owner, ok := parsePartyOwner(partyID); ok && owner != s.nodeID {
		rep, err := s.callRemote(ctx, owner, partyBusRequest{Op: "promote", PartyID: partyID, Actor: actor, Target: target})
		if err != nil {
			return nil, err
		}
		return rep.Party, nil
	}

	var notifs []realtime.Notification
	var outParty *Party

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrPartyUnavailable
	}
	rec := s.parties[partyID]
	if rec == nil {
		s.mu.Unlock()
		return nil, ErrPartyNotFound
	}
	if rec.party.Leader != actor {
		s.mu.Unlock()
		return nil, ErrPartyPermission
	}
	if !hasMember(rec.party, target) {
		s.mu.Unlock()
		return nil, ErrNotFound
	}
	if rec.party.Leader == target {
		cp := clone(rec.party)
		s.mu.Unlock()
		return &cp, nil
	}
	rec.party.Leader = target
	cp := clone(rec.party)
	outParty = &cp
	notifs = s.memberNotificationsLocked(rec.party, realtime.CodePartyUpdated, actor, PartyUpdatePayload{
		Party:  cp,
		Reason: "promoted",
		Actor:  actor,
		Target: target,
	}, "")
	s.mu.Unlock()

	s.sendNotifications(ctx, notifs)
	return outParty, nil
}

// CloseParty disbands partyID when called by the leader, cancelling any
// pending matchmaking ticket and notifying every member.
func (s *PartyService) CloseParty(ctx context.Context, partyID, actor string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validAccount(actor) {
		return ErrInvalidAccount
	}
	if partyID == "" {
		return ErrPartyNotFound
	}
	if owner, ok := parsePartyOwner(partyID); ok && owner != s.nodeID {
		_, err := s.callRemote(ctx, owner, partyBusRequest{Op: "close", PartyID: partyID, Actor: actor})
		return err
	}

	var cancelTicket uint64
	var notifs []realtime.Notification
	now := s.now()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrPartyUnavailable
	}
	rec := s.parties[partyID]
	if rec == nil {
		s.mu.Unlock()
		return ErrPartyNotFound
	}
	if rec.party.Leader != actor {
		s.mu.Unlock()
		return ErrPartyPermission
	}
	cancelTicket = s.clearPendingLocked(rec.party)
	payload, _ := json.Marshal(PartyClosedPayload{PartyID: partyID, Reason: "closed", Actor: actor})
	for _, m := range rec.party.Members {
		s.untrackMemberLocked(partyID, m.ID)
		s.cancelGraceLocked(partyID, m.ID)
		notifs = append(notifs, realtime.Notification{
			To:      m.ID,
			Code:    realtime.CodePartyClosed,
			Subject: partyID,
			Sender:  actor,
			Content: payload,
			Created: now,
		})
	}
	delete(s.parties, partyID)
	s.mu.Unlock()

	if cancelTicket != 0 && s.mm != nil {
		s.mm.Cancel(cancelTicket)
	}
	s.sendNotifications(ctx, notifs)
	return nil
}

// SetOpen changes whether partyID admits joins directly or requires leader
// approval, when called by the party leader.
func (s *PartyService) SetOpen(ctx context.Context, partyID, actor string, open bool) (*Party, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validAccount(actor) {
		return nil, ErrInvalidAccount
	}
	if partyID == "" {
		return nil, ErrPartyNotFound
	}
	if owner, ok := parsePartyOwner(partyID); ok && owner != s.nodeID {
		rep, err := s.callRemote(ctx, owner, partyBusRequest{Op: "set_open", PartyID: partyID, Actor: actor, Open: open})
		if err != nil {
			return nil, err
		}
		return rep.Party, nil
	}

	var notifs []realtime.Notification
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrPartyUnavailable
	}
	rec := s.parties[partyID]
	if rec == nil {
		s.mu.Unlock()
		return nil, ErrPartyNotFound
	}
	if rec.party.Leader != actor {
		s.mu.Unlock()
		return nil, ErrPartyPermission
	}
	rec.party.Open = open
	cp := clone(rec.party)
	notifs = s.memberNotificationsLocked(rec.party, realtime.CodePartyUpdated, actor, PartyUpdatePayload{
		Party:  cp,
		Reason: "open_changed",
		Actor:  actor,
	}, "")
	s.mu.Unlock()

	s.sendNotifications(ctx, notifs)
	return &cp, nil
}

// SetLabel updates partyID's label when called by the party leader.
func (s *PartyService) SetLabel(ctx context.Context, partyID, actor, label string) (*Party, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validAccount(actor) {
		return nil, ErrInvalidAccount
	}
	if !validPartyLabel(label) {
		return nil, ErrPartyInvalid
	}
	if partyID == "" {
		return nil, ErrPartyNotFound
	}
	if owner, ok := parsePartyOwner(partyID); ok && owner != s.nodeID {
		rep, err := s.callRemote(ctx, owner, partyBusRequest{Op: "set_label", PartyID: partyID, Actor: actor, Label: label})
		if err != nil {
			return nil, err
		}
		return rep.Party, nil
	}

	var notifs []realtime.Notification
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrPartyUnavailable
	}
	rec := s.parties[partyID]
	if rec == nil {
		s.mu.Unlock()
		return nil, ErrPartyNotFound
	}
	if rec.party.Leader != actor {
		s.mu.Unlock()
		return nil, ErrPartyPermission
	}
	rec.party.Label = label
	cp := clone(rec.party)
	notifs = s.memberNotificationsLocked(rec.party, realtime.CodePartyUpdated, actor, PartyUpdatePayload{
		Party:  cp,
		Reason: "label_changed",
		Actor:  actor,
	}, "")
	s.mu.Unlock()

	s.sendNotifications(ctx, notifs)
	return &cp, nil
}

// Queue builds and submits one matchmaking ticket containing every current
// member of partyID and properties (#1689) when called by the party leader.
// It refuses with ErrPartyPending if a ticket is already pending.
func (s *PartyService) Queue(ctx context.Context, partyID, leader, mode, region string, properties QueueProperties) (*Party, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validAccount(leader) {
		return nil, ErrInvalidAccount
	}
	if partyID == "" {
		return nil, ErrPartyNotFound
	}
	if owner, ok := parsePartyOwner(partyID); ok && owner != s.nodeID {
		propsCopy := properties
		rep, err := s.callRemote(ctx, owner, partyBusRequest{
			Op:         "queue",
			PartyID:    partyID,
			Actor:      leader,
			Mode:       mode,
			Region:     region,
			Properties: &propsCopy,
		})
		if err != nil {
			return nil, err
		}
		return rep.Party, nil
	}
	if s.mm == nil {
		return nil, ErrMatchmakerNotConfigured
	}

	now := s.now()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrPartyUnavailable
	}
	rec := s.parties[partyID]
	if rec == nil {
		s.mu.Unlock()
		return nil, ErrPartyNotFound
	}
	if rec.party.Leader != leader {
		s.mu.Unlock()
		return nil, ErrPartyPermission
	}
	if rec.party.Pending {
		s.mu.Unlock()
		return nil, ErrPartyPending
	}
	ticketID := s.allocTicketID()
	members := make([]string, len(rec.party.Members))
	for i, m := range rec.party.Members {
		members[i] = m.ID
	}
	ticket := gameserver.Ticket{
		ID:            ticketID,
		Mode:          mode,
		Region:        region,
		Rating:        properties.Rating,
		Party:         members,
		EnqueuedAt:    now,
		Deadline:      properties.Deadline,
		Strings:       maps.Clone(properties.Strings),
		Numbers:       maps.Clone(properties.Numbers),
		Query:         slices.Clone(properties.Query),
		MinCount:      properties.MinCount,
		MaxCount:      properties.MaxCount,
		CountMultiple: properties.CountMultiple,
	}
	rec.party.Pending = true
	rec.party.TicketID = ticketID
	s.byTicket[ticketID] = partyID
	s.mu.Unlock()

	if err := s.mm.Enqueue(ticket); err != nil {
		s.mu.Lock()
		if cur := s.parties[partyID]; cur != nil && cur.party.TicketID == ticketID {
			cur.party.Pending = false
			cur.party.TicketID = 0
		}
		if s.byTicket[ticketID] == partyID {
			delete(s.byTicket, ticketID)
		}
		s.mu.Unlock()
		return nil, err
	}

	var notifs []realtime.Notification
	var out *Party
	s.mu.Lock()
	cur := s.parties[partyID]
	if cur == nil || !cur.party.Pending || cur.party.TicketID != ticketID {
		s.mu.Unlock()
		// Membership changed concurrently while Enqueue ran; cancel the ticket.
		s.mm.Cancel(ticketID)
		return nil, ErrPartyNotPending
	}
	cp := clone(cur.party)
	out = &cp
	notifs = s.memberNotificationsLocked(cur.party, realtime.CodePartyUpdated, leader, PartyUpdatePayload{
		Party:  cp,
		Reason: "queued",
		Actor:  leader,
	}, "")
	s.mu.Unlock()

	s.sendNotifications(ctx, notifs)
	return out, nil
}

// CancelQueue cancels partyID's pending matchmaking ticket when called by the leader.
func (s *PartyService) CancelQueue(ctx context.Context, partyID, leader string) (*Party, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validAccount(leader) {
		return nil, ErrInvalidAccount
	}
	if partyID == "" {
		return nil, ErrPartyNotFound
	}
	if owner, ok := parsePartyOwner(partyID); ok && owner != s.nodeID {
		rep, err := s.callRemote(ctx, owner, partyBusRequest{Op: "cancel_queue", PartyID: partyID, Actor: leader})
		if err != nil {
			return nil, err
		}
		return rep.Party, nil
	}

	var cancelTicket uint64
	var notifs []realtime.Notification
	var out *Party

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrPartyUnavailable
	}
	rec := s.parties[partyID]
	if rec == nil {
		s.mu.Unlock()
		return nil, ErrPartyNotFound
	}
	if rec.party.Leader != leader {
		s.mu.Unlock()
		return nil, ErrPartyPermission
	}
	if !rec.party.Pending {
		cp := clone(rec.party)
		s.mu.Unlock()
		return &cp, nil
	}
	cancelTicket = s.clearPendingLocked(rec.party)
	cp := clone(rec.party)
	out = &cp
	notifs = s.memberNotificationsLocked(rec.party, realtime.CodePartyUpdated, leader, PartyUpdatePayload{
		Party:  cp,
		Reason: "queue_cancelled",
		Actor:  leader,
	}, "")
	s.mu.Unlock()

	if cancelTicket != 0 && s.mm != nil {
		s.mm.Cancel(cancelTicket)
	}
	s.sendNotifications(ctx, notifs)
	return out, nil
}

// DeliverMatch clears the party's pending ticket state while keeping members
// together and pushes the Matchup and/or per-member seat reservations (#1691)
// to every member via realtime notifications.
func (s *PartyService) DeliverMatch(ctx context.Context, match PartyMatch) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if match.PartyID == "" && match.TicketID == 0 {
		return ErrPartyInvalid
	}
	if match.PartyID != "" {
		if owner, ok := parsePartyOwner(match.PartyID); ok && owner != s.nodeID {
			_, err := s.callRemote(ctx, owner, partyBusRequest{Op: "deliver_match", PartyID: match.PartyID, Match: &match})
			return err
		}
	}

	var notifs []realtime.Notification
	now := s.now()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrPartyUnavailable
	}
	partyID := match.PartyID
	if partyID == "" {
		partyID = s.byTicket[match.TicketID]
	}
	if partyID == "" {
		s.mu.Unlock()
		if match.PartyID == "" && s.bus != nil {
			_, err := s.callRemote(ctx, "", partyBusRequest{Op: "deliver_match", Match: &match})
			return err
		}
		return ErrPartyNotFound
	}
	rec := s.parties[partyID]
	if rec == nil {
		s.mu.Unlock()
		return ErrPartyNotFound
	}
	if !rec.party.Pending || (match.TicketID != 0 && rec.party.TicketID != match.TicketID) {
		s.mu.Unlock()
		return ErrPartyNotPending
	}
	ticketID := rec.party.TicketID
	s.clearPendingLocked(rec.party)

	mode := match.Mode
	region := match.Region
	if match.Matchup != nil {
		if mode == "" {
			mode = match.Matchup.Mode
		}
		if region == "" {
			region = match.Matchup.Region
		}
	}

	for _, m := range rec.party.Members {
		var resPtr *gameserver.SignedReservation
		if match.Reservations != nil {
			if r, ok := match.Reservations[m.ID]; ok {
				cp := r
				resPtr = &cp
			}
		}
		payload, _ := json.Marshal(PartyMatchPayload{
			PartyID:     partyID,
			TicketID:    ticketID,
			Mode:        mode,
			Region:      region,
			Matchup:     match.Matchup,
			Server:      match.Server,
			Room:        match.Room,
			Reservation: resPtr,
		})
		notifs = append(notifs, realtime.Notification{
			To:      m.ID,
			Code:    realtime.CodePartyMatchFound,
			Subject: partyID,
			Content: payload,
			Created: now,
		})
	}
	s.mu.Unlock()

	s.sendNotifications(ctx, notifs)
	return nil
}

// ExpireTicket clears pending queue state for ticketID when the matchmaker
// expires a ticket without forming a match.
func (s *PartyService) ExpireTicket(ctx context.Context, ticketID uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ticketID == 0 {
		return ErrPartyInvalid
	}
	var notifs []realtime.Notification
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrPartyUnavailable
	}
	partyID := s.byTicket[ticketID]
	if partyID == "" {
		s.mu.Unlock()
		if s.bus != nil {
			_, err := s.callRemote(ctx, "", partyBusRequest{Op: "expire_ticket", TicketID: ticketID})
			return err
		}
		return ErrPartyNotPending
	}
	rec := s.parties[partyID]
	if rec == nil || !rec.party.Pending || rec.party.TicketID != ticketID {
		delete(s.byTicket, ticketID)
		s.mu.Unlock()
		return ErrPartyNotPending
	}
	s.clearPendingLocked(rec.party)
	cp := clone(rec.party)
	notifs = s.memberNotificationsLocked(rec.party, realtime.CodePartyUpdated, "", PartyUpdatePayload{
		Party:  cp,
		Reason: "queue_expired",
	}, "")
	s.mu.Unlock()

	s.sendNotifications(ctx, notifs)
	return nil
}

// SendData relays a small rate-limited application message from sender to all
// other members of partyID.
func (s *PartyService) SendData(ctx context.Context, partyID, sender string, opcode int, payload []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validAccount(sender) {
		return ErrInvalidAccount
	}
	if len(payload) > s.maxDataBytes {
		return ErrPartyDataTooLarge
	}
	if partyID == "" {
		return ErrPartyNotFound
	}
	if owner, ok := parsePartyOwner(partyID); ok && owner != s.nodeID {
		_, err := s.callRemote(ctx, owner, partyBusRequest{
			Op:      "data",
			PartyID: partyID,
			Actor:   sender,
			Opcode:  opcode,
			Payload: slices.Clone(payload),
		})
		return err
	}

	now := s.now()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrPartyUnavailable
	}
	rec := s.parties[partyID]
	if rec == nil {
		s.mu.Unlock()
		return ErrPartyNotFound
	}
	if !hasMember(rec.party, sender) {
		s.mu.Unlock()
		return ErrPartyPermission
	}
	if s.dataLim != nil {
		if _, ok := s.dataLim.reserve(partyID+"\x00"+sender, now); !ok {
			s.mu.Unlock()
			return ErrRateLimited
		}
	}

	encoded, _ := json.Marshal(PartyDataPayload{
		PartyID: partyID,
		Sender:  sender,
		Opcode:  opcode,
		Payload: slices.Clone(payload),
	})
	var notifs []realtime.Notification
	for _, m := range rec.party.Members {
		if m.ID == sender {
			continue
		}
		notifs = append(notifs, realtime.Notification{
			To:      m.ID,
			Code:    realtime.CodePartyData,
			Subject: partyID,
			Sender:  sender,
			Content: encoded,
			Created: now,
		})
	}
	s.mu.Unlock()

	s.sendNotifications(ctx, notifs)
	return nil
}

// HandleDisconnect starts the LeaderGracePeriod countdown for account in any
// local party it belongs to. If account remains offline when the grace period
// elapses, it is removed and leadership passes deterministically to the oldest
// remaining member.
func (s *PartyService) HandleDisconnect(account string) {
	if !validAccount(account) || s.leaderGrace < 0 {
		return
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	partySet := s.memberParties[account]
	for partyID := range partySet {
		key := graceKey{partyID: partyID, account: account}
		if _, exists := s.graceTimers[key]; exists {
			continue
		}
		gen := s.graceSeq.Add(1)
		delay := s.leaderGrace
		timer := time.AfterFunc(delay, func() {
			s.onGraceExpired(partyID, account, gen)
		})
		s.graceTimers[key] = &graceTimerEntry{gen: gen, at: now, timer: timer}
	}
}

// HandleReconnect cancels any pending disconnect grace countdown for account.
func (s *PartyService) HandleReconnect(account string) {
	if !validAccount(account) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for partyID := range s.memberParties[account] {
		s.cancelGraceLocked(partyID, account)
	}
}

// SweepDisconnected immediately removes any disconnected members whose
// disconnect time is at least LeaderGracePeriod earlier than Now, useful with
// deterministic fake clocks in tests. Returns the number of removals performed.
func (s *PartyService) SweepDisconnected(ctx context.Context) int {
	if s.leaderGrace < 0 {
		return 0
	}
	now := s.now()
	type candidate struct {
		partyID string
		account string
		gen     uint64
	}
	var expired []candidate

	s.mu.Lock()
	for k, entry := range s.graceTimers {
		if !now.Before(entry.at.Add(s.leaderGrace)) {
			expired = append(expired, candidate{partyID: k.partyID, account: k.account, gen: entry.gen})
		}
	}
	s.mu.Unlock()

	removed := 0
	for _, c := range expired {
		if s.expireGrace(ctx, c.partyID, c.account, c.gen) {
			removed++
		}
	}
	return removed
}

func (s *PartyService) handleStatusEvent(ev realtime.StatusEvent) {
	if ev.Online {
		s.HandleReconnect(ev.Account)
	} else {
		s.HandleDisconnect(ev.Account)
	}
}

func (s *PartyService) onGraceExpired(partyID, account string, gen uint64) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()
	if s.baseCtx.Err() != nil {
		return
	}
	_ = s.expireGrace(s.baseCtx, partyID, account, gen)
}

func (s *PartyService) expireGrace(ctx context.Context, partyID, account string, gen uint64) bool {
	if s.rt != nil {
		if _, online := s.rt.Online(account); online {
			s.mu.Lock()
			if entry := s.graceTimers[graceKey{partyID: partyID, account: account}]; entry != nil && entry.gen == gen {
				if entry.timer != nil {
					entry.timer.Stop()
				}
				delete(s.graceTimers, graceKey{partyID: partyID, account: account})
			}
			s.mu.Unlock()
			return false
		}
	}

	s.mu.Lock()
	key := graceKey{partyID: partyID, account: account}
	entry := s.graceTimers[key]
	if s.closed || entry == nil || entry.gen != gen {
		s.mu.Unlock()
		return false
	}
	if entry.timer != nil {
		entry.timer.Stop()
	}
	delete(s.graceTimers, key)
	s.mu.Unlock()

	_, _, err := s.removeMember(ctx, partyID, account, "leader_timeout", "")
	return err == nil
}

func (s *PartyService) removeMember(ctx context.Context, partyID, member, reason, actor string) (*Party, bool, error) {
	var cancelTicket uint64
	var notifs []realtime.Notification
	var out *Party

	now := s.now()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, false, ErrPartyUnavailable
	}
	rec := s.parties[partyID]
	if rec == nil {
		s.mu.Unlock()
		return nil, false, ErrPartyNotFound
	}
	rec.party.Requests = removeString(rec.party.Requests, member)
	delete(rec.invites, member)
	idx := memberIndex(rec.party, member)
	if idx < 0 {
		cp := clone(rec.party)
		s.mu.Unlock()
		return &cp, false, nil
	}

	wasLeader := rec.party.Leader == member
	rec.party.Members = append(rec.party.Members[:idx], rec.party.Members[idx+1:]...)
	s.untrackMemberLocked(partyID, member)
	s.cancelGraceLocked(partyID, member)
	cancelTicket = s.clearPendingLocked(rec.party)

	if len(rec.party.Members) == 0 {
		delete(s.parties, partyID)
		closedPayload, _ := json.Marshal(PartyClosedPayload{PartyID: partyID, Reason: "disbanded", Actor: actor})
		notifs = []realtime.Notification{{
			To:      member,
			Code:    realtime.CodePartyClosed,
			Subject: partyID,
			Sender:  actor,
			Content: closedPayload,
			Created: now,
		}}
		s.mu.Unlock()
		if cancelTicket != 0 && s.mm != nil {
			s.mm.Cancel(cancelTicket)
		}
		s.sendNotifications(ctx, notifs)
		return nil, true, nil
	}

	if wasLeader {
		rec.party.Leader = rec.party.Members[0].ID
	}
	effectiveReason := reason
	if effectiveReason == "leader_timeout" && !wasLeader {
		effectiveReason = "member_timeout"
	}
	cp := clone(rec.party)
	out = &cp
	notifs = s.memberNotificationsLocked(rec.party, realtime.CodePartyUpdated, actor, PartyUpdatePayload{
		Party:  cp,
		Reason: effectiveReason,
		Actor:  actor,
		Target: member,
	}, "")
	s.mu.Unlock()

	if cancelTicket != 0 && s.mm != nil {
		s.mm.Cancel(cancelTicket)
	}
	s.sendNotifications(ctx, notifs)
	return out, true, nil
}

func (s *PartyService) checkPartyBlocks(ctx context.Context, partyID, candidate string) error {
	if s.friends == nil {
		return nil
	}
	s.mu.Lock()
	rec := s.parties[partyID]
	if rec == nil {
		s.mu.Unlock()
		return ErrPartyNotFound
	}
	members := make([]string, len(rec.party.Members))
	for i, m := range rec.party.Members {
		members[i] = m.ID
	}
	s.mu.Unlock()

	for _, m := range members {
		if m == candidate {
			continue
		}
		blocked, err := s.friends.Blocked(ctx, m, candidate)
		if err != nil {
			return err
		}
		if blocked {
			return ErrBlocked
		}
	}
	return nil
}

func (s *PartyService) memberNotificationsLocked(p *Party, code int, sender string, payload any, exclude string) []realtime.Notification {
	raw, _ := json.Marshal(payload)
	now := s.now()
	out := make([]realtime.Notification, 0, len(p.Members))
	for _, m := range p.Members {
		if m.ID == exclude {
			continue
		}
		out = append(out, realtime.Notification{
			To:      m.ID,
			Code:    code,
			Subject: p.ID,
			Sender:  sender,
			Content: raw,
			Created: now,
		})
	}
	return out
}

func (s *PartyService) sendNotifications(ctx context.Context, notifs []realtime.Notification) {
	if len(notifs) == 0 {
		return
	}
	if ctx == nil || ctx.Err() != nil {
		ctx = s.baseCtx
	}
	for _, n := range notifs {
		if s.rt != nil {
			_, _ = s.rt.Notify(ctx, n)
		}
		if s.notifier != nil {
			s.notifier.NotifyPartyEvent(ctx, n)
		}
	}
}

func (s *PartyService) clearPendingLocked(p *Party) uint64 {
	id := p.TicketID
	if id != 0 {
		delete(s.byTicket, id)
	}
	p.Pending = false
	p.TicketID = 0
	return id
}

func (s *PartyService) pruneInvitesLocked(rec *partyRecord, now time.Time) {
	if s.inviteTTL <= 0 {
		return
	}
	for acct, inv := range rec.invites {
		if !inv.expires.IsZero() && !now.Before(inv.expires) {
			delete(rec.invites, acct)
		}
	}
}

func (s *PartyService) trackMemberLocked(partyID, account string) {
	set := s.memberParties[account]
	if set == nil {
		set = make(map[string]struct{})
		s.memberParties[account] = set
	}
	set[partyID] = struct{}{}
}

func (s *PartyService) untrackMemberLocked(partyID, account string) {
	set := s.memberParties[account]
	if set == nil {
		return
	}
	delete(set, partyID)
	if len(set) == 0 {
		delete(s.memberParties, account)
	}
}

func (s *PartyService) cancelGraceLocked(partyID, account string) {
	key := graceKey{partyID: partyID, account: account}
	if entry := s.graceTimers[key]; entry != nil {
		if entry.timer != nil {
			entry.timer.Stop()
		}
		delete(s.graceTimers, key)
	}
}

func (s *PartyService) allocTicketID() uint64 {
	if s.nextTicketFn != nil {
		if id := s.nextTicketFn(); id != 0 {
			return id
		}
	}
	seq := s.ticketSeq.Add(1) & 0xffffffff
	if seq == 0 {
		seq = s.ticketSeq.Add(1) & 0xffffffff
	}
	return s.nodeTicketHi | seq
}

func hasMember(p *Party, account string) bool {
	return memberIndex(p, account) >= 0
}

func memberIndex(p *Party, account string) int {
	for i, m := range p.Members {
		if m.ID == account {
			return i
		}
	}
	return -1
}

func parsePartyOwner(partyID string) (string, bool) {
	rest, ok := strings.CutPrefix(partyID, "p_")
	if !ok {
		return "", false
	}
	idx := strings.LastIndexByte(rest, '_')
	if idx <= 0 || idx == len(rest)-1 {
		return "", false
	}
	return rest[:idx], true
}

// --- Cross-process Bus RPC ---

type partyBusRequest struct {
	RequestID  string           `json:"requestId"`
	Origin     string           `json:"origin"`
	Op         string           `json:"op"`
	PartyID    string           `json:"partyId,omitempty"`
	Actor      string           `json:"actor,omitempty"`
	Target     string           `json:"target,omitempty"`
	Open       bool             `json:"open,omitempty"`
	Label      string           `json:"label,omitempty"`
	Mode       string           `json:"mode,omitempty"`
	Region     string           `json:"region,omitempty"`
	Properties *QueueProperties `json:"properties,omitempty"`
	Match      *PartyMatch      `json:"match,omitempty"`
	TicketID   uint64           `json:"ticketId,omitempty"`
	Opcode     int              `json:"opcode,omitempty"`
	Payload    []byte           `json:"payload,omitempty"`
}

type partyBusReply struct {
	RequestID  string          `json:"requestId"`
	Party      *Party          `json:"party,omitempty"`
	JoinResult PartyJoinResult `json:"joinResult,omitempty"`
	Left       bool            `json:"left,omitempty"`
	ErrorCode  string          `json:"errorCode,omitempty"`
	ErrorMsg   string          `json:"errorMsg,omitempty"`
}

func (s *PartyService) callRemote(ctx context.Context, owner string, req partyBusRequest) (partyBusReply, error) {
	if s.bus == nil {
		return partyBusReply{}, ErrPartyNotFound
	}
	reqID := s.nodeID + "-" + strconv.FormatUint(s.rpcSeq.Add(1), 10)
	req.RequestID = reqID
	req.Origin = s.nodeID

	raw, err := json.Marshal(req)
	if err != nil {
		return partyBusReply{}, err
	}

	ch := make(chan partyBusReply, 1)
	s.pendingMu.Lock()
	if s.rpcClosed {
		s.pendingMu.Unlock()
		return partyBusReply{}, ErrPartyUnavailable
	}
	s.pendingRPC[reqID] = ch
	s.pendingMu.Unlock()

	defer func() {
		s.pendingMu.Lock()
		delete(s.pendingRPC, reqID)
		s.pendingMu.Unlock()
	}()

	rpcCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		rpcCtx, cancel = context.WithTimeout(ctx, s.rpcTimeout)
		defer cancel()
	}

	if err := s.bus.Publish(rpcCtx, realtime.BusEvent{
		V:       realtime.ProtocolVersion,
		Kind:    busKindPartyRPC,
		Origin:  s.nodeID,
		To:      owner,
		Payload: raw,
	}); err != nil {
		return partyBusReply{}, err
	}

	select {
	case rep := <-ch:
		if rep.ErrorCode != "" {
			return partyBusReply{}, errorFromCode(rep.ErrorCode, rep.ErrorMsg)
		}
		return rep, nil
	case <-rpcCtx.Done():
		return partyBusReply{}, fmt.Errorf("%w: %w", ErrPartyUnavailable, rpcCtx.Err())
	case <-s.baseCtx.Done():
		return partyBusReply{}, ErrPartyUnavailable
	}
}

func (s *PartyService) handleBusEvent(ev realtime.BusEvent) {
	if ev.Origin == s.nodeID {
		return
	}
	switch ev.Kind {
	case busKindPartyReply:
		if ev.To != "" && ev.To != s.nodeID {
			return
		}
		var rep partyBusReply
		if err := json.Unmarshal(ev.Payload, &rep); err != nil || rep.RequestID == "" {
			return
		}
		s.pendingMu.Lock()
		ch := s.pendingRPC[rep.RequestID]
		delete(s.pendingRPC, rep.RequestID)
		s.pendingMu.Unlock()
		if ch != nil {
			select {
			case ch <- rep:
			default:
			}
		}

	case busKindPartyRPC:
		if ev.To != "" && ev.To != s.nodeID {
			return
		}
		var req partyBusRequest
		if err := json.Unmarshal(ev.Payload, &req); err != nil || req.RequestID == "" || req.Origin == "" {
			return
		}
		broadcast := ev.To == ""
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			s.serveBusRPC(req, broadcast)
		}()
	}
}

func (s *PartyService) serveBusRPC(req partyBusRequest, broadcast bool) {
	ctx, cancel := context.WithTimeout(s.baseCtx, s.rpcTimeout)
	defer cancel()

	var rep partyBusReply
	rep.RequestID = req.RequestID

	var err error
	switch req.Op {
	case "get":
		rep.Party, err = s.Get(ctx, req.PartyID)
	case "join":
		rep.Party, rep.JoinResult, err = s.Join(ctx, req.PartyID, req.Actor)
	case "accept":
		rep.Party, err = s.Accept(ctx, req.PartyID, req.Actor, req.Target)
	case "decline":
		rep.Party, err = s.Decline(ctx, req.PartyID, req.Actor, req.Target)
	case "invite":
		err = s.Invite(ctx, req.PartyID, req.Actor, req.Target)
	case "leave":
		rep.Party, rep.Left, err = s.leave(ctx, req.PartyID, req.Actor)
	case "kick":
		rep.Party, err = s.Kick(ctx, req.PartyID, req.Actor, req.Target)
	case "promote":
		rep.Party, err = s.Promote(ctx, req.PartyID, req.Actor, req.Target)
	case "close":
		err = s.CloseParty(ctx, req.PartyID, req.Actor)
	case "set_open":
		rep.Party, err = s.SetOpen(ctx, req.PartyID, req.Actor, req.Open)
	case "set_label":
		rep.Party, err = s.SetLabel(ctx, req.PartyID, req.Actor, req.Label)
	case "queue":
		var props QueueProperties
		if req.Properties != nil {
			props = *req.Properties
		}
		rep.Party, err = s.Queue(ctx, req.PartyID, req.Actor, req.Mode, req.Region, props)
	case "cancel_queue":
		rep.Party, err = s.CancelQueue(ctx, req.PartyID, req.Actor)
	case "data":
		err = s.SendData(ctx, req.PartyID, req.Actor, req.Opcode, req.Payload)
	case "deliver_match":
		if req.Match == nil {
			err = ErrPartyInvalid
		} else {
			if broadcast {
				s.mu.Lock()
				_, owns := s.byTicket[req.Match.TicketID]
				s.mu.Unlock()
				if !owns {
					return
				}
			}
			err = s.DeliverMatch(ctx, *req.Match)
		}
	case "expire_ticket":
		if broadcast {
			s.mu.Lock()
			_, owns := s.byTicket[req.TicketID]
			s.mu.Unlock()
			if !owns {
				return
			}
		}
		err = s.ExpireTicket(ctx, req.TicketID)
	default:
		err = ErrPartyInvalid
	}

	if err != nil {
		code, msg := errorToCode(err)
		rep.ErrorCode = code
		rep.ErrorMsg = msg
	}

	raw, marshalErr := json.Marshal(rep)
	if marshalErr != nil {
		return
	}
	_ = s.bus.Publish(ctx, realtime.BusEvent{
		V:       realtime.ProtocolVersion,
		Kind:    busKindPartyReply,
		Origin:  s.nodeID,
		To:      req.Origin,
		Payload: raw,
	})
}

// --- WebSocket Envelope Handler ---

type partySocketRequest struct {
	Action     string           `json:"action"`
	PartyID    string           `json:"partyId,omitempty"`
	Account    string           `json:"account,omitempty"`
	MaxSize    int              `json:"maxSize,omitempty"`
	Open       bool             `json:"open,omitempty"`
	Label      string           `json:"label,omitempty"`
	Mode       string           `json:"mode,omitempty"`
	Region     string           `json:"region,omitempty"`
	Properties *QueueProperties `json:"properties,omitempty"`
	Opcode     int              `json:"opcode,omitempty"`
	Payload    []byte           `json:"payload,omitempty"`
}

func (s *PartyService) handleSocketMessage(ctx context.Context, account string, env realtime.Envelope) (any, error) {
	var req partySocketRequest
	if err := realtime.DecodeBody(env.Body, &req); err != nil {
		return nil, realtime.ErrorBody{Code: "bad_request", Message: "invalid party request"}
	}

	var reply any
	var err error

	switch req.Action {
	case "create":
		reply, err = s.Create(ctx, account, req.MaxSize, req.Open, req.Label)
	case "get":
		p, getErr := s.Get(ctx, req.PartyID)
		if getErr == nil && !hasMember(p, account) {
			err = ErrPartyPermission
		} else {
			reply, err = p, getErr
		}
	case "join":
		p, res, joinErr := s.Join(ctx, req.PartyID, account)
		if joinErr == nil {
			if res != PartyJoined && !hasMember(p, account) {
				p = nil
			}
			reply = PartySocketJoinResult{Party: p, Result: res}
		}
		err = joinErr
	case "accept":
		target := req.Account
		if target == "" {
			target = account
		}
		reply, err = s.Accept(ctx, req.PartyID, account, target)
	case "decline":
		target := req.Account
		if target == "" {
			target = account
		}
		p, decErr := s.Decline(ctx, req.PartyID, account, target)
		if decErr == nil {
			if !hasMember(p, account) {
				reply = map[string]bool{"declined": true}
			} else {
				reply = p
			}
		}
		err = decErr
	case "invite":
		err = s.Invite(ctx, req.PartyID, account, req.Account)
		if err == nil {
			reply = map[string]bool{"invited": true}
		}
	case "leave":
		p, left, leaveErr := s.leave(ctx, req.PartyID, account)
		if leaveErr == nil {
			if !left {
				p = nil
			}
			reply = PartySocketLeaveResult{Party: p}
		}
		err = leaveErr
	case "kick":
		reply, err = s.Kick(ctx, req.PartyID, account, req.Account)
	case "promote":
		reply, err = s.Promote(ctx, req.PartyID, account, req.Account)
	case "close":
		err = s.CloseParty(ctx, req.PartyID, account)
		if err == nil {
			reply = map[string]bool{"closed": true}
		}
	case "set_open":
		reply, err = s.SetOpen(ctx, req.PartyID, account, req.Open)
	case "set_label":
		reply, err = s.SetLabel(ctx, req.PartyID, account, req.Label)
	case "queue":
		var props QueueProperties
		if req.Properties != nil {
			props = *req.Properties
		}
		reply, err = s.Queue(ctx, req.PartyID, account, req.Mode, req.Region, props)
	case "cancel_queue":
		reply, err = s.CancelQueue(ctx, req.PartyID, account)
	case "data":
		err = s.SendData(ctx, req.PartyID, account, req.Opcode, req.Payload)
		if err == nil {
			reply = map[string]bool{"sent": true}
		}
	default:
		return nil, realtime.ErrorBody{Code: "bad_request", Message: "unknown party action"}
	}

	if err != nil {
		code, msg := errorToCode(err)
		return nil, realtime.ErrorBody{Code: code, Message: msg}
	}
	return reply, nil
}

var partyErrorCodes = []struct {
	err  error
	code string
}{
	{ErrPartyNotFound, "party_not_found"},
	{ErrPartyFull, "party_full"},
	{ErrPartyClosed, "party_closed"},
	{ErrPartyPermission, "permission_denied"},
	{ErrPartyAlreadyMember, "already_member"},
	{ErrPartyPending, "party_pending"},
	{ErrPartyNotPending, "party_not_pending"},
	{ErrPartyDataTooLarge, "payload_too_large"},
	{ErrMatchmakerNotConfigured, "matchmaker_unavailable"},
	{ErrPartyUnavailable, "unavailable"},
	{ErrPartyInvalid, "bad_request"},
	{ErrBlocked, "blocked"},
	{ErrRateLimited, "rate_limited"},
	{ErrInvalidAccount, "invalid_account"},
	{ErrNotFound, "not_found"},
	{gameserver.ErrInvalidTicket, "invalid_ticket"},
	{gameserver.ErrDuplicateTicket, "duplicate_ticket"},
}

func errorToCode(err error) (string, string) {
	for _, entry := range partyErrorCodes {
		if errors.Is(err, entry.err) {
			return entry.code, err.Error()
		}
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "unavailable", err.Error()
	}
	return "bad_request", err.Error()
}

func errorFromCode(code, msg string) error {
	for _, entry := range partyErrorCodes {
		if entry.code == code {
			return entry.err
		}
	}
	if msg != "" {
		return errors.New(msg)
	}
	return errors.New(code)
}
