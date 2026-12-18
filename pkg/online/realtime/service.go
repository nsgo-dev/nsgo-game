package realtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/cors"
)

// DuplicatePolicy controls what happens when a second socket connects for an
// (account, device) pair that already has an active session.
type DuplicatePolicy int

const (
	// DuplicateReplaceOld closes the earlier session with CloseReplaced (4000)
	// and admits the newer connection. This is the zero-value default.
	DuplicateReplaceOld DuplicatePolicy = iota
	// DuplicateRejectNew refuses the newer handshake with HTTP 409 Conflict
	// while keeping the existing session open.
	DuplicateRejectNew
)

// TokenVerifier verifies an account token presented during the WebSocket
// handshake or HTTP API request and returns the authenticated account ID.
type TokenVerifier func(ctx context.Context, token string) (accountID string, err error)

// FriendLister returns the account IDs that a newly connected account should
// automatically follow for online status updates.
type FriendLister interface {
	Friends(ctx context.Context, account string) ([]string, error)
}

// FriendListerFunc adapts a function to FriendLister.
type FriendListerFunc func(ctx context.Context, account string) ([]string, error)

// Friends calls f(ctx, account).
func (f FriendListerFunc) Friends(ctx context.Context, account string) ([]string, error) {
	return f(ctx, account)
}

// MessageHandler handles a custom client-to-server Envelope type on an
// authenticated WebSocket session. When err is non-nil, an ErrorBody (if err
// unwraps to ErrorBody) or generic error envelope is sent back to the session;
// otherwise, if env.ID is non-empty, an ack envelope is sent carrying reply as
// optional JSON data.
type MessageHandler func(ctx context.Context, account string, env Envelope) (reply any, err error)

// Config configures a realtime Service.
type Config struct {
	// Verify authenticates bearer tokens on WebSocket handshakes and HTTP
	// notification endpoints. Required for Handler(); may be nil if Service is
	// only used in-process.
	Verify TokenVerifier

	// Store persists notifications marked Persistent. When nil, NewMemoryStore()
	// is used.
	Store Store

	// Bus distributes notifications, status changes, and duplicate-session kicks
	// across service replicas. When nil, NewMemoryBus() is used.
	Bus Bus

	// Friends, when non-nil, lists friend account IDs to automatically follow
	// whenever an account connects a socket (up to MaxFollow).
	Friends FriendLister

	// AllowedOrigins lists browser origins allowed to call HTTP endpoints and
	// open WebSockets. Validated with the same rules as accounts and cloudsave.
	// When empty, clients without an Origin header (native games) are allowed,
	// and browser requests with an Origin header must match the request Host.
	AllowedOrigins []string

	// MaxFollow caps how many accounts one session may follow simultaneously.
	// Zero uses DefaultMaxFollow (200).
	MaxFollow int

	// DuplicatePolicy controls duplicate (account, device) connections.
	// Zero uses DuplicateReplaceOld.
	DuplicatePolicy DuplicatePolicy

	// OutboxSize bounds outbound WebSocket frames queued per session.
	// Zero uses DefaultOutboxSize (64).
	OutboxSize int

	// PingInterval sets how often the server sends RFC 6455 Ping frames.
	// Zero uses 30s; a negative value disables server pings.
	PingInterval time.Duration

	// PongTimeout sets the read idle deadline refreshed on each incoming frame
	// or Pong. Zero uses 60s.
	PongTimeout time.Duration

	// WriteTimeout bounds each individual WebSocket frame write. Zero uses 10s.
	WriteTimeout time.Duration

	// Now supplies the clock for timestamps. Zero uses time.Now.
	Now func() time.Time
}

type sessionKey struct {
	account string
	device  string
}

type presenceEntry struct {
	online  bool
	status  string
	updated time.Time
}

// Service manages authenticated realtime WebSocket sessions, online status
// fan-out, and persistent notification delivery. It is safe for concurrent use.
type Service struct {
	cfg            Config
	nodeID         string
	store          Store
	bus            Bus
	busCancel      func()
	allowedOrigins map[string]bool

	ephemeralID atomic.Uint64
	sessionSeq  atomic.Uint64

	mu           sync.RWMutex
	closed       bool
	byDevice     map[sessionKey]*wsSession
	byAccount    map[string]map[*wsSession]struct{}
	byID         map[string]*wsSession
	followers    map[string]map[*wsSession]struct{}
	presence     map[string]presenceEntry
	remote       map[string]map[string]presenceEntry
	handlers     map[string]MessageHandler
	statusSubSeq uint64
	statusSubs   map[uint64]func(StatusEvent)

	baseCtx    context.Context
	baseCancel context.CancelFunc
	closeOnce  sync.Once
	wg         sync.WaitGroup
}

// NewService constructs a Service from cfg, subscribing to cfg.Bus so events
// published on other replicas reach locally connected sessions.
func NewService(cfg Config) (*Service, error) {
	if err := cors.ValidateOrigins(cfg.AllowedOrigins); err != nil {
		return nil, fmt.Errorf("realtime: %w", err)
	}
	if cfg.MaxFollow < 0 {
		return nil, errors.New("realtime: maxFollow must be non-negative")
	}
	if cfg.MaxFollow == 0 {
		cfg.MaxFollow = DefaultMaxFollow
	}
	if cfg.DuplicatePolicy != DuplicateReplaceOld && cfg.DuplicatePolicy != DuplicateRejectNew {
		return nil, fmt.Errorf("realtime: unknown duplicate policy %d", cfg.DuplicatePolicy)
	}
	if cfg.OutboxSize <= 0 {
		cfg.OutboxSize = DefaultOutboxSize
	}
	if cfg.PingInterval == 0 {
		cfg.PingInterval = 30 * time.Second
	}
	if cfg.PongTimeout <= 0 {
		cfg.PongTimeout = 60 * time.Second
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = 10 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	store := cfg.Store
	if store == nil {
		store = NewMemoryStore()
	}
	bus := cfg.Bus
	if bus == nil {
		bus = NewMemoryBus()
	}

	origins := make(map[string]bool, len(cfg.AllowedOrigins))
	for _, o := range cfg.AllowedOrigins {
		origins[strings.ToLower(o)] = true
	}

	var rnd [8]byte
	_, _ = rand.Read(rnd[:])

	baseCtx, baseCancel := context.WithCancel(context.Background())

	s := &Service{
		cfg:            cfg,
		nodeID:         hex.EncodeToString(rnd[:]),
		store:          store,
		bus:            bus,
		allowedOrigins: origins,
		byDevice:       make(map[sessionKey]*wsSession),
		byAccount:      make(map[string]map[*wsSession]struct{}),
		byID:           make(map[string]*wsSession),
		followers:      make(map[string]map[*wsSession]struct{}),
		presence:       make(map[string]presenceEntry),
		remote:         make(map[string]map[string]presenceEntry),
		handlers:       make(map[string]MessageHandler),
		statusSubs:     make(map[uint64]func(StatusEvent)),
		baseCtx:        baseCtx,
		baseCancel:     baseCancel,
	}

	cancel, err := bus.Subscribe(context.Background(), s.handleBusEvent)
	if err != nil {
		baseCancel()
		return nil, fmt.Errorf("realtime: subscribe bus: %w", err)
	}
	s.busCancel = cancel
	return s, nil
}

// Store returns the persistent notification Store configured for the service.
func (s *Service) Store() Store { return s.store }

// Bus returns the cross-process Bus configured for the service.
func (s *Service) Bus() Bus { return s.bus }

// NodeID returns this service instance's unique replica identifier.
func (s *Service) NodeID() string { return s.nodeID }

// RegisterHandler registers fn to handle custom client-to-server Envelope
// messages of msgType (such as TypeParty). Built-in types (ping, follow,
// unfollow, status, welcome, notification, ack, error) cannot be overridden.
// The returned function unregisters the handler.
func (s *Service) RegisterHandler(msgType string, fn MessageHandler) (func(), error) {
	if msgType == "" || fn == nil {
		return nil, errors.New("realtime: invalid message handler")
	}
	switch msgType {
	case TypeWelcome, TypeNotification, TypeStatus, TypeFollow, TypeUnfollow, TypePing, TypeAck, TypeError:
		return nil, fmt.Errorf("realtime: cannot override built-in message type %q", msgType)
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, ErrClosed
	}
	if s.handlers == nil {
		s.handlers = make(map[string]MessageHandler)
	}
	s.handlers[msgType] = fn
	s.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			delete(s.handlers, msgType)
			s.mu.Unlock()
		})
	}, nil
}

// AddStatusListener registers fn to be invoked whenever any account transitions
// online or offline across local and remote replica sessions. The returned
// function unregisters the listener.
func (s *Service) AddStatusListener(fn func(StatusEvent)) func() {
	if fn == nil {
		return func() {}
	}
	s.mu.Lock()
	if s.statusSubs == nil {
		s.statusSubs = make(map[uint64]func(StatusEvent))
	}
	s.statusSubSeq++
	id := s.statusSubSeq
	s.statusSubs[id] = fn
	s.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			delete(s.statusSubs, id)
			s.mu.Unlock()
		})
	}
}

func (s *Service) statusListenersLocked() []func(StatusEvent) {
	if len(s.statusSubs) == 0 {
		return nil
	}
	out := make([]func(StatusEvent), 0, len(s.statusSubs))
	for _, fn := range s.statusSubs {
		out = append(out, fn)
	}
	return out
}

func notifyStatusListeners(listeners []func(StatusEvent), ev StatusEvent) {
	for _, fn := range listeners {
		fn(ev)
	}
}

func (s *Service) getMessageHandler(msgType string) MessageHandler {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.handlers[msgType]
}

// Close unsubscribes from the Bus, closes all active WebSocket connections
// with close code 1001 (Going Away), and waits for session goroutines to exit.
func (s *Service) Close() error {
	s.closeOnce.Do(func() {
		if s.baseCancel != nil {
			s.baseCancel()
		}
		if s.busCancel != nil {
			s.busCancel()
		}
		s.mu.Lock()
		s.closed = true
		sessions := make([]*wsSession, 0, len(s.byID))
		for _, sess := range s.byID {
			sessions = append(sessions, sess)
		}
		s.mu.Unlock()

		for _, sess := range sessions {
			sess.closeWith(1001, "server shutting down")
		}
		s.wg.Wait()
	})
	return nil
}

// Notify delivers n to n.To. When n.Persistent is true, n is first saved in
// the service's Store so offline recipients can retrieve it later via
// GET /v1/notifications. When n.Persistent is false, n is delivered only to
// currently connected sessions (locally and across replicas via Bus) and
// dropped if the recipient is offline.
func (s *Service) Notify(ctx context.Context, n Notification) (Notification, error) {
	if err := ctx.Err(); err != nil {
		return Notification{}, err
	}
	if err := ValidateNotification(n); err != nil {
		return Notification{}, err
	}
	s.mu.RLock()
	closed := s.closed
	s.mu.RUnlock()
	if closed {
		return Notification{}, ErrClosed
	}

	n = CloneNotification(n)
	if n.Created.IsZero() {
		n.Created = s.now()
	} else {
		n.Created = n.Created.UTC().Truncate(time.Millisecond)
	}

	if n.Persistent {
		saved, err := s.store.Save(ctx, n)
		if err != nil {
			return Notification{}, err
		}
		n = saved
	} else {
		n.ID = s.ephemeralID.Add(1)
	}

	s.deliverNotificationLocal(n)

	ev := BusEvent{
		V:            ProtocolVersion,
		Kind:         BusEventNotification,
		Origin:       s.nodeID,
		To:           n.To,
		Notification: &n,
	}
	if encoded, err := json.Marshal(ev); err == nil && len(encoded) > MaxBusPayloadBytes {
		if n.Persistent {
			ev = BusEvent{
				V:              ProtocolVersion,
				Kind:           BusEventNotificationRef,
				Origin:         s.nodeID,
				To:             n.To,
				NotificationID: n.ID,
			}
		}
	}
	if err := s.bus.Publish(ctx, ev); err != nil {
		return n, err
	}
	return n, nil
}

// ListNotifications returns one cursor-paginated page of account's persistent
// notifications, newest first.
func (s *Service) ListNotifications(ctx context.Context, account string, cursor string, limit int) (Page, error) {
	return s.store.List(ctx, account, cursor, limit)
}

// DeleteNotification deletes account's persistent notification id, or returns
// ErrNotFound if it does not exist or belongs to another account.
func (s *Service) DeleteNotification(ctx context.Context, account string, id uint64) error {
	return s.store.Delete(ctx, account, id)
}

// Online reports account's current online status and status text as known by
// this service (combining local sessions and remote replica status updates).
func (s *Service) Online(account string) (StatusEvent, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if st, ok := s.statusLocked(account); ok && st.Online {
		return st, true
	}
	return StatusEvent{Account: account, Online: false}, false
}

// SetStatus updates an online account's status string (up to MaxStatusBytes)
// and fans out the updated StatusEvent to local and remote followers.
func (s *Service) SetStatus(ctx context.Context, account, status string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ValidateAccount(account); err != nil {
		return err
	}
	if err := ValidateStatus(status); err != nil {
		return err
	}

	now := s.now()
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	if len(s.byAccount[account]) == 0 {
		s.mu.Unlock()
		return nil
	}
	entry := presenceEntry{online: true, status: status, updated: now}
	s.presence[account] = entry
	st := StatusEvent{Account: account, Online: true, Status: status, Updated: now}
	targets := s.followerSnapshotLocked(account)
	s.mu.Unlock()

	s.pushStatusToSessions(targets, st)
	return s.bus.Publish(ctx, BusEvent{
		V:      ProtocolVersion,
		Kind:   BusEventStatus,
		Origin: s.nodeID,
		Status: &st,
	})
}

// Follow adds target accounts to the active session for (account, device),
// respecting MaxFollow, and pushes each newly followed account's current status.
func (s *Service) Follow(account, device string, targets ...string) error {
	s.mu.RLock()
	sess := s.byDevice[sessionKey{account: account, device: device}]
	s.mu.RUnlock()
	if sess == nil {
		return ErrNotFound
	}
	return s.followSession(sess, targets)
}

// Unfollow removes target accounts from the active session for (account, device).
func (s *Service) Unfollow(account, device string, targets ...string) error {
	s.mu.RLock()
	sess := s.byDevice[sessionKey{account: account, device: device}]
	s.mu.RUnlock()
	if sess == nil {
		return ErrNotFound
	}
	s.unfollowSession(sess, targets)
	return nil
}

func (s *Service) now() time.Time {
	return s.cfg.Now().UTC().Truncate(time.Millisecond)
}

func (s *Service) nextSessionID() string {
	n := s.sessionSeq.Add(1)
	return s.nodeID + "-" + strconv.FormatUint(n, 10)
}

func (s *Service) statusLocked(account string) (StatusEvent, bool) {
	var best presenceEntry
	var found bool
	if len(s.byAccount[account]) > 0 {
		best = s.presence[account]
		best.online = true
		found = true
	}
	for _, r := range s.remote[account] {
		if !r.online {
			continue
		}
		if !found || r.updated.After(best.updated) || (r.updated.Equal(best.updated) && r.status != "" && best.status == "") {
			best = r
			found = true
		}
	}
	if found {
		return StatusEvent{
			Account: account,
			Online:  true,
			Status:  best.status,
			Updated: best.updated,
		}, true
	}
	return StatusEvent{Account: account, Online: false}, false
}

func (s *Service) followerSnapshotLocked(account string) []*wsSession {
	set := s.followers[account]
	if len(set) == 0 {
		return nil
	}
	out := make([]*wsSession, 0, len(set))
	for sess := range set {
		out = append(out, sess)
	}
	return out
}

func (s *Service) deliverNotificationLocal(n Notification) {
	frame, err := EncodeEnvelope(TypeNotification, strconv.FormatUint(n.ID, 10), n)
	if err != nil {
		return
	}
	s.mu.RLock()
	set := s.byAccount[n.To]
	if len(set) == 0 {
		s.mu.RUnlock()
		return
	}
	sessions := make([]*wsSession, 0, len(set))
	for sess := range set {
		sessions = append(sessions, sess)
	}
	s.mu.RUnlock()

	for _, sess := range sessions {
		sess.enqueueText(frame)
	}
}

func (s *Service) pushStatusToSessions(sessions []*wsSession, st StatusEvent) {
	if len(sessions) == 0 {
		return
	}
	frame, err := EncodeEnvelope(TypeStatus, "", st)
	if err != nil {
		return
	}
	for _, sess := range sessions {
		sess.enqueueText(frame)
	}
}

func (s *Service) registerSession(sess *wsSession) (replaced *wsSession, publishOnline bool, emitOnline bool, statusEv StatusEvent, followers []*wsSession, err error) {
	key := sessionKey{account: sess.account, device: sess.device}
	now := s.now()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, false, false, StatusEvent{}, nil, ErrClosed
	}
	existing := s.byDevice[key]
	if existing != nil && s.cfg.DuplicatePolicy == DuplicateRejectNew {
		return nil, false, false, StatusEvent{}, nil, ErrDuplicateSession
	}
	if existing != nil {
		replaced = existing
		delete(s.byID, existing.id)
		if acctSet := s.byAccount[existing.account]; acctSet != nil {
			delete(acctSet, existing)
		}
		for target := range existing.following {
			if fset := s.followers[target]; fset != nil {
				delete(fset, existing)
				if len(fset) == 0 {
					delete(s.followers, target)
				}
			}
		}
		clear(existing.following)
	}

	acctSet := s.byAccount[sess.account]
	wasLocalOnline := len(acctSet) > 0 || replaced != nil
	remotePrev, wasRemoteOnline := s.statusLocked(sess.account)
	if acctSet == nil {
		acctSet = make(map[*wsSession]struct{})
		s.byAccount[sess.account] = acctSet
	}
	acctSet[sess] = struct{}{}
	s.byDevice[key] = sess
	s.byID[sess.id] = sess
	// Increment wg while holding s.mu and !s.closed so Close()'s wg.Wait() can never race with Add(1).
	s.wg.Add(1)

	if !wasLocalOnline {
		publishOnline = true
		inheritedStatus := ""
		if wasRemoteOnline {
			inheritedStatus = remotePrev.Status
		}
		s.presence[sess.account] = presenceEntry{online: true, status: inheritedStatus, updated: now}
		statusEv = StatusEvent{Account: sess.account, Online: true, Status: inheritedStatus, Updated: now}
		if !wasRemoteOnline {
			emitOnline = true
			followers = s.followerSnapshotLocked(sess.account)
		}
	}
	return replaced, publishOnline, emitOnline, statusEv, followers, nil
}

func (s *Service) unregisterSession(sess *wsSession) (publishOffline bool, emitOffline bool, statusEv StatusEvent, followers []*wsSession) {
	key := sessionKey{account: sess.account, device: sess.device}
	now := s.now()

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.byID[sess.id] != sess {
		// Already removed (e.g. replaced by a newer socket).
		return false, false, StatusEvent{}, nil
	}
	delete(s.byID, sess.id)
	if s.byDevice[key] == sess {
		delete(s.byDevice, key)
	}
	for target := range sess.following {
		if fset := s.followers[target]; fset != nil {
			delete(fset, sess)
			if len(fset) == 0 {
				delete(s.followers, target)
			}
		}
	}
	clear(sess.following)

	if acctSet := s.byAccount[sess.account]; acctSet != nil {
		delete(acctSet, sess)
		if len(acctSet) == 0 {
			delete(s.byAccount, sess.account)
			delete(s.presence, sess.account)
			publishOffline = true
			statusEv = StatusEvent{Account: sess.account, Online: false, Updated: now}
			if len(s.remote[sess.account]) == 0 {
				emitOffline = true
				followers = s.followerSnapshotLocked(sess.account)
			}
		}
	}
	return publishOffline, emitOffline, statusEv, followers
}

func (s *Service) followSession(sess *wsSession, accounts []string) error {
	unique := make([]string, 0, min(len(accounts), s.cfg.MaxFollow))
	seen := make(map[string]struct{}, min(len(accounts), s.cfg.MaxFollow))
	for _, acct := range accounts {
		if err := ValidateAccount(acct); err != nil {
			return err
		}
		if _, dup := seen[acct]; dup {
			continue
		}
		if len(unique) >= s.cfg.MaxFollow {
			return ErrFollowLimit
		}
		seen[acct] = struct{}{}
		unique = append(unique, acct)
	}

	s.mu.Lock()
	if s.byID[sess.id] != sess {
		s.mu.Unlock()
		return ErrClosed
	}
	newTargets := make([]string, 0, len(unique))
	for _, acct := range unique {
		if _, already := sess.following[acct]; !already {
			newTargets = append(newTargets, acct)
		}
	}
	if len(sess.following)+len(newTargets) > s.cfg.MaxFollow {
		s.mu.Unlock()
		return ErrFollowLimit
	}
	snapshots := make([]StatusEvent, 0, len(newTargets))
	for _, acct := range newTargets {
		sess.following[acct] = struct{}{}
		fset := s.followers[acct]
		if fset == nil {
			fset = make(map[*wsSession]struct{})
			s.followers[acct] = fset
		}
		fset[sess] = struct{}{}
		st, _ := s.statusLocked(acct)
		snapshots = append(snapshots, st)
	}
	s.mu.Unlock()

	for _, st := range snapshots {
		if frame, err := EncodeEnvelope(TypeStatus, "", st); err == nil {
			sess.enqueueText(frame)
		}
	}
	return nil
}

func (s *Service) unfollowSession(sess *wsSession, accounts []string) {
	if len(accounts) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byID[sess.id] != sess || len(sess.following) == 0 {
		return
	}
	for _, acct := range accounts {
		if _, ok := sess.following[acct]; !ok {
			continue
		}
		delete(sess.following, acct)
		if fset := s.followers[acct]; fset != nil {
			delete(fset, sess)
			if len(fset) == 0 {
				delete(s.followers, acct)
			}
		}
		if len(sess.following) == 0 {
			return
		}
	}
}

func (s *Service) autoFollowFriends(ctx context.Context, sess *wsSession) {
	if s.cfg.Friends == nil {
		return
	}
	friends, err := s.cfg.Friends.Friends(ctx, sess.account)
	if err != nil || len(friends) == 0 {
		return
	}
	filtered := make([]string, 0, min(len(friends), s.cfg.MaxFollow))
	seen := make(map[string]struct{}, len(friends))
	for _, acct := range friends {
		if acct == sess.account || ValidateAccount(acct) != nil {
			continue
		}
		if _, dup := seen[acct]; dup {
			continue
		}
		seen[acct] = struct{}{}
		filtered = append(filtered, acct)
		if len(filtered) >= s.cfg.MaxFollow {
			break
		}
	}
	if len(filtered) > 0 {
		_ = s.followSession(sess, filtered)
	}
}

func (s *Service) handleBusEvent(ev BusEvent) {
	if ev.Origin == s.nodeID {
		return
	}
	switch ev.Kind {
	case BusEventNotification:
		if ev.Notification != nil {
			s.deliverNotificationLocal(*ev.Notification)
		}
	case BusEventNotificationRef:
		if ev.To != "" && ev.NotificationID > 0 {
			ctx, cancel := context.WithTimeout(s.baseCtx, 5*time.Second)
			defer cancel()
			if n, err := s.store.Get(ctx, ev.To, ev.NotificationID); err == nil {
				s.deliverNotificationLocal(n)
			}
		}
	case BusEventStatus:
		if ev.Status == nil || ev.Status.Account == "" {
			return
		}
		st := *ev.Status
		origin := ev.Origin
		if origin == "" {
			origin = "remote"
		}
		s.mu.Lock()
		prev, wasOnline := s.statusLocked(st.Account)
		var transition *StatusEvent
		if st.Online {
			origins := s.remote[st.Account]
			if origins == nil {
				origins = make(map[string]presenceEntry)
				s.remote[st.Account] = origins
			}
			origins[origin] = presenceEntry{
				online:  true,
				status:  st.Status,
				updated: st.Updated,
			}
			if !wasOnline {
				evCopy := st
				transition = &evCopy
			}
			if wasOnline && st.Status == prev.Status {
				s.mu.Unlock()
				return
			}
		} else {
			if origins := s.remote[st.Account]; origins != nil {
				delete(origins, origin)
				if len(origins) == 0 {
					delete(s.remote, st.Account)
				}
			}
			// If the account is still connected locally or on another replica,
			// do not fan out a false offline transition.
			if len(s.byAccount[st.Account]) > 0 || len(s.remote[st.Account]) > 0 {
				s.mu.Unlock()
				return
			}
			if wasOnline {
				evCopy := st
				transition = &evCopy
			}
		}
		followers := s.followerSnapshotLocked(st.Account)
		var listeners []func(StatusEvent)
		if transition != nil {
			listeners = s.statusListenersLocked()
		}
		s.mu.Unlock()
		s.pushStatusToSessions(followers, st)
		if transition != nil {
			notifyStatusListeners(listeners, *transition)
		}
	case BusEventKick:
		if ev.To == "" || s.cfg.DuplicatePolicy != DuplicateReplaceOld {
			return
		}
		key := sessionKey{account: ev.To, device: ev.Device}
		var publishOffline bool
		var offlineAccount string
		s.mu.Lock()
		existing := s.byDevice[key]
		if existing != nil && existing.id != ev.SessionID {
			delete(s.byDevice, key)
			delete(s.byID, existing.id)
			if acctSet := s.byAccount[existing.account]; acctSet != nil {
				delete(acctSet, existing)
				if len(acctSet) == 0 {
					delete(s.byAccount, existing.account)
					delete(s.presence, existing.account)
					publishOffline = true
					offlineAccount = existing.account
				}
			}
			for target := range existing.following {
				if fset := s.followers[target]; fset != nil {
					delete(fset, existing)
					if len(fset) == 0 {
						delete(s.followers, target)
					}
				}
			}
			clear(existing.following)
		} else {
			existing = nil
		}
		s.mu.Unlock()
		if existing != nil {
			existing.closeWith(CloseReplaced, "replaced by newer session")
		}
		if publishOffline {
			// Inform other replicas that this node no longer holds a session for offlineAccount.
			st := StatusEvent{Account: offlineAccount, Online: false, Updated: s.now()}
			pubCtx, pubCancel := context.WithTimeout(s.baseCtx, 5*time.Second)
			_ = s.bus.Publish(pubCtx, BusEvent{
				V:      ProtocolVersion,
				Kind:   BusEventStatus,
				Origin: s.nodeID,
				Status: &st,
			})
			pubCancel()
		}
	}
}

func (s *Service) originAllowed(origin, reqHost string) bool {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return false
	}
	normalized := strings.ToLower(u.Scheme + "://" + u.Host)
	if len(s.allowedOrigins) > 0 {
		return s.allowedOrigins[normalized]
	}
	return strings.EqualFold(u.Host, reqHost)
}

func (s *Service) hasActiveDeviceSession(account, device string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.byDevice[sessionKey{account: account, device: device}] != nil
}

// ActiveSessions returns the number of currently open local WebSocket sessions.
func (s *Service) ActiveSessions() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.byID)
}

// Following returns a sorted copy of the accounts currently followed by
// (account, device)'s local session, or nil if no such session exists.
func (s *Service) Following(account, device string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sess := s.byDevice[sessionKey{account: account, device: device}]
	if sess == nil {
		return nil
	}
	out := make([]string, 0, len(sess.following))
	for acct := range sess.following {
		out = append(out, acct)
	}
	slices.Sort(out)
	return out
}
