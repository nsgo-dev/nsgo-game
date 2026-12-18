package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/realtime"
	"github.com/nsgo-dev/nsgo-game/pkg/online/wsclient"
)

// State reports the client's current connection lifecycle state.
type State int

const (
	// StateDisconnected means the client is not currently connected (either not started yet or waiting for a backoff retry).
	StateDisconnected State = iota
	// StateConnecting means a WebSocket dial or welcome handshake is in progress.
	StateConnecting
	// StateConnected means the WebSocket is open and has received its welcome frame.
	StateConnected
	// StateClosed means Close was called (or the session was permanently replaced) and no further reconnects will occur.
	StateClosed
)

// EventKind identifies the type of an Event queued for the game loop.
type EventKind int

const (
	// EventConnected reports that the socket opened and completed its welcome handshake.
	EventConnected EventKind = iota + 1
	// EventDisconnected reports that the socket closed or dropped.
	EventDisconnected
	// EventNotification carries a pushed realtime.Notification.
	EventNotification
	// EventStatus carries a pushed realtime.StatusEvent for a followed account.
	EventStatus
	// EventError carries a server error envelope or dial/protocol failure.
	EventError
)

// Event is one game-loop event popped by Poll or visited by Drain.
type Event struct {
	Kind         EventKind
	Account      string
	Device       string
	Session      string
	MaxFollow    int
	Notification *realtime.Notification
	Status       *realtime.StatusEvent
	Code         string
	Message      string
	CloseCode    int
	CloseReason  string
	Err          error
}

// Socket is the minimal WebSocket connection interface used by Client.
// *wsclient.Client satisfies it on both native targets and js/wasm; tests may
// supply an in-process implementation through Options.Dial.
type Socket interface {
	SendText(text string) error
	Recv() (wsclient.Message, bool)
	State() wsclient.State
	Err() error
	CloseStatus() (code int, reason string)
	Close(code int, reason string) error
}

// DialFunc opens one Socket connection to rawURL with opts.
type DialFunc func(ctx context.Context, rawURL string, opts wsclient.Options) (Socket, error)

// Options configures a realtime Client.
type Options struct {
	// URL is either the service base URL (http:// or https://, e.g. "https://api.example.com"
	// or "https://api.example.com/realtime") or the full socket URL (ws:// or wss:// ending
	// in /v1/socket).
	URL string

	// Token is a static bearer token used when TokenProvider is nil.
	Token string

	// TokenProvider returns a fresh bearer token for each dial and HTTP request.
	// When set, it takes precedence over Token.
	TokenProvider func(ctx context.Context) (string, error)

	// Device is an optional device identifier bound to the session (one socket
	// per account per device).
	Device string

	// InitialBackoff is the first reconnect delay after a failed dial or drop.
	// Zero uses 250ms.
	InitialBackoff time.Duration

	// MaxBackoff caps exponential reconnect backoff. Zero uses 30s.
	MaxBackoff time.Duration

	// PollInterval sets how often the background pump checks wsclient.Client.Recv.
	// Zero uses 5ms.
	PollInterval time.Duration

	// MaxEvents bounds queued game-loop events; when full, the oldest event is
	// dropped and Dropped increments. Zero uses 256; negative is unbounded.
	MaxEvents int

	// HTTPClient is used by ListNotifications and DeleteNotification. Zero uses
	// http.DefaultClient.
	HTTPClient *http.Client

	// Dial overrides wsclient.Dial when non-nil (useful for deterministic tests).
	Dial DialFunc
}

const (
	defaultInitialBackoff = 250 * time.Millisecond
	defaultMaxBackoff     = 30 * time.Second
	defaultPollInterval   = 5 * time.Millisecond
	defaultMaxEvents      = 256
)

// ServerError is returned by Client.Request when the server replies with an
// error envelope for that request ID.
type ServerError struct {
	Code    string
	Message string
}

// Error implements the error interface.
func (e *ServerError) Error() string {
	if e.Message != "" {
		return "realtime/client: " + e.Code + ": " + e.Message
	}
	return "realtime/client: " + e.Code
}

type requestResult struct {
	data json.RawMessage
	err  error
}

// Client maintains one reconnecting realtime WebSocket connection and exposes
// non-blocking event polling for a game loop, plus HTTP inbox helpers. It is
// safe for concurrent use.
type Client struct {
	wsURL   string
	httpURL string
	opts    Options
	dial    DialFunc
	httpCli *http.Client

	reqSeq atomic.Uint64

	mu        sync.Mutex
	state     State
	started   bool
	closed    bool
	sock      Socket
	events    []Event
	dropped   int
	following map[string]struct{}
	status    string
	hasStatus bool
	pending   map[string]chan requestResult

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New validates opts and returns a Client ready for Start.
func New(opts Options) (*Client, error) {
	wsURL, httpURL, err := resolveURLs(opts.URL, opts.Device)
	if err != nil {
		return nil, err
	}
	if err := realtime.ValidateDevice(opts.Device); err != nil {
		return nil, err
	}
	if opts.Token == "" && opts.TokenProvider == nil {
		return nil, errors.New("realtime/client: need Token or TokenProvider")
	}
	if opts.InitialBackoff <= 0 {
		opts.InitialBackoff = defaultInitialBackoff
	}
	if opts.MaxBackoff <= 0 {
		opts.MaxBackoff = defaultMaxBackoff
	}
	if opts.MaxBackoff < opts.InitialBackoff {
		opts.MaxBackoff = opts.InitialBackoff
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = defaultPollInterval
	}
	if opts.MaxEvents == 0 {
		opts.MaxEvents = defaultMaxEvents
	}
	dialFn := opts.Dial
	if dialFn == nil {
		dialFn = func(ctx context.Context, rawURL string, wopts wsclient.Options) (Socket, error) {
			return wsclient.Dial(ctx, rawURL, wopts)
		}
	}
	httpCli := opts.HTTPClient
	if httpCli == nil {
		httpCli = http.DefaultClient
	}
	return &Client{
		wsURL:     wsURL,
		httpURL:   httpURL,
		opts:      opts,
		dial:      dialFn,
		httpCli:   httpCli,
		state:     StateDisconnected,
		following: make(map[string]struct{}),
		pending:   make(map[string]chan requestResult),
	}, nil
}

func resolveURLs(rawURL, device string) (wsURL, httpBase string, err error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return "", "", fmt.Errorf("realtime/client: invalid URL %q", rawURL)
	}
	var wsScheme, httpScheme string
	switch u.Scheme {
	case "ws", "http":
		wsScheme, httpScheme = "ws", "http"
	case "wss", "https":
		wsScheme, httpScheme = "wss", "https"
	default:
		return "", "", fmt.Errorf("realtime/client: unsupported URL scheme %q", u.Scheme)
	}

	cleanPath := strings.TrimSuffix(u.Path, "/")
	var basePath, socketPath string
	if strings.HasSuffix(cleanPath, "/v1/socket") {
		socketPath = cleanPath
		basePath = strings.TrimSuffix(cleanPath, "/v1/socket")
	} else {
		basePath = cleanPath
		socketPath = cleanPath + "/v1/socket"
	}

	wsu := *u
	wsu.Scheme = wsScheme
	wsu.Path = socketPath
	wsu.Fragment = ""
	if device != "" {
		q := wsu.Query()
		q.Set("device", device)
		wsu.RawQuery = q.Encode()
	}

	httpu := *u
	httpu.Scheme = httpScheme
	httpu.Path = basePath
	httpu.RawQuery = ""
	httpu.Fragment = ""

	return wsu.String(), strings.TrimSuffix(httpu.String(), "/"), nil
}

// Start launches the background connection and reconnect loop. Calling Start
// more than once or after Close is a no-op.
func (c *Client) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.Lock()
	if c.started || c.closed {
		c.mu.Unlock()
		return
	}
	c.started = true
	loopCtx, cancel := context.WithCancel(ctx)
	c.cancel = cancel
	c.wg.Add(1)
	c.mu.Unlock()

	go c.runLoop(loopCtx)
}

// Close stops reconnecting, closes any active socket cleanly, and waits for
// the background goroutine to finish. It is safe to call multiple times.
func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		c.wg.Wait()
		return nil
	}
	c.closed = true
	c.state = StateClosed
	cancel := c.cancel
	sock := c.sock
	c.sock = nil
	pending := c.pending
	c.pending = nil
	c.mu.Unlock()

	for _, ch := range pending {
		ch <- requestResult{err: realtime.ErrClosed}
	}
	if cancel != nil {
		cancel()
	}
	if sock != nil {
		_ = sock.Close(wsclient.CloseNormal, "client closed")
	}
	c.wg.Wait()
	return nil
}

// State returns the client's current connection state.
func (c *Client) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// Poll pops the oldest queued Event without blocking, returning false when the
// queue is empty. Call Poll (or Drain) from the game loop's Update method.
func (c *Client) Poll() (Event, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.events) == 0 {
		return Event{}, false
	}
	ev := c.events[0]
	c.events[0] = Event{}
	c.events = c.events[1:]
	if len(c.events) == 0 {
		c.events = nil
	}
	return ev, true
}

// Drain pops every currently queued Event in arrival order and passes it to fn,
// returning how many events were drained.
func (c *Client) Drain(fn func(Event)) int {
	c.mu.Lock()
	if len(c.events) == 0 {
		c.mu.Unlock()
		return 0
	}
	batch := c.events
	c.events = nil
	c.mu.Unlock()

	for _, ev := range batch {
		if fn != nil {
			fn(ev)
		}
	}
	return len(batch)
}

// Buffered returns the number of queued events waiting for Poll or Drain.
func (c *Client) Buffered() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.events)
}

// Dropped returns how many queued events were dropped because the event queue
// reached Options.MaxEvents.
func (c *Client) Dropped() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.dropped
}

// Follow subscribes to online status updates for accounts. The followed set is
// remembered and automatically re-sent after reconnects.
func (c *Client) Follow(accounts ...string) error {
	for _, acct := range accounts {
		if err := realtime.ValidateAccount(acct); err != nil {
			return err
		}
	}
	if len(accounts) == 0 {
		return nil
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return realtime.ErrClosed
	}
	for _, acct := range accounts {
		c.following[acct] = struct{}{}
	}
	sock := c.sock
	connected := c.state == StateConnected
	c.mu.Unlock()

	if connected && sock != nil {
		return c.sendEnvelope(sock, realtime.TypeFollow, realtime.FollowBody{Accounts: accounts})
	}
	return nil
}

// Unfollow stops receiving online status updates for accounts and removes them
// from the reconnect replay set.
func (c *Client) Unfollow(accounts ...string) error {
	if len(accounts) == 0 {
		return nil
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return realtime.ErrClosed
	}
	for _, acct := range accounts {
		delete(c.following, acct)
	}
	sock := c.sock
	connected := c.state == StateConnected
	c.mu.Unlock()

	if connected && sock != nil {
		return c.sendEnvelope(sock, realtime.TypeUnfollow, realtime.FollowBody{Accounts: accounts})
	}
	return nil
}

// SetStatus sets the local user's short status string (up to 128 bytes) and
// replays it automatically after reconnects.
func (c *Client) SetStatus(status string) error {
	if err := realtime.ValidateStatus(status); err != nil {
		return err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return realtime.ErrClosed
	}
	c.status = status
	c.hasStatus = true
	sock := c.sock
	connected := c.state == StateConnected
	c.mu.Unlock()

	if connected && sock != nil {
		return c.sendEnvelope(sock, realtime.TypeStatus, realtime.SetStatusBody{Status: status})
	}
	return nil
}

// Send transmits an application-level envelope (such as realtime.TypeParty) over
// the active WebSocket without waiting for an acknowledgement.
func (c *Client) Send(msgType string, body any) error {
	if msgType == "" {
		return errors.New("realtime/client: empty message type")
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return realtime.ErrClosed
	}
	sock := c.sock
	connected := c.state == StateConnected
	c.mu.Unlock()
	if !connected || sock == nil {
		return errors.New("realtime/client: not connected")
	}
	return c.sendEnvelope(sock, msgType, body)
}

// Request transmits an application-level envelope (such as realtime.TypeParty)
// over the active WebSocket and waits for the matching server ack (returning
// AckBody.Data) or error envelope.
func (c *Client) Request(ctx context.Context, msgType string, body any) (json.RawMessage, error) {
	if msgType == "" {
		return nil, errors.New("realtime/client: empty message type")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id := "c-" + strconv.FormatUint(c.reqSeq.Add(1), 10)
	frame, err := realtime.EncodeEnvelope(msgType, id, body)
	if err != nil {
		return nil, err
	}

	ch := make(chan requestResult, 1)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, realtime.ErrClosed
	}
	sock := c.sock
	if c.state != StateConnected || sock == nil {
		c.mu.Unlock()
		return nil, errors.New("realtime/client: not connected")
	}
	if c.pending == nil {
		c.pending = make(map[string]chan requestResult)
	}
	c.pending[id] = ch
	c.mu.Unlock()

	if err := sock.SendText(string(frame)); err != nil {
		c.takePending(id)
		return nil, err
	}

	select {
	case res := <-ch:
		return res.data, res.err
	case <-ctx.Done():
		c.takePending(id)
		return nil, ctx.Err()
	}
}

func (c *Client) takePending(id string) chan requestResult {
	if id == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ch, ok := c.pending[id]
	if ok {
		delete(c.pending, id)
	}
	return ch
}

func (c *Client) failAllPending(err error) {
	c.mu.Lock()
	pending := c.pending
	if len(pending) > 0 {
		c.pending = make(map[string]chan requestResult)
	}
	c.mu.Unlock()
	for _, ch := range pending {
		ch <- requestResult{err: err}
	}
}

// ListNotifications fetches one cursor-paginated page of persistent
// notifications over HTTP (GET /v1/notifications).
func (c *Client) ListNotifications(ctx context.Context, cursor string, limit int) (realtime.Page, error) {
	token, err := c.token(ctx)
	if err != nil {
		return realtime.Page{}, err
	}
	u, err := url.Parse(c.httpURL + "/v1/notifications")
	if err != nil {
		return realtime.Page{}, err
	}
	q := u.Query()
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return realtime.Page{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.httpCli.Do(req)
	if err != nil {
		return realtime.Page{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return realtime.Page{}, httpResponseError(resp)
	}
	var page realtime.Page
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&page); err != nil {
		return realtime.Page{}, fmt.Errorf("realtime/client: decode notifications: %w", err)
	}
	return page, nil
}

// DeleteNotification deletes one persistent notification belonging to the
// signed-in account over HTTP (DELETE /v1/notifications/{id}).
func (c *Client) DeleteNotification(ctx context.Context, id uint64) error {
	if id == 0 {
		return realtime.ErrNotFound
	}
	token, err := c.token(ctx)
	if err != nil {
		return err
	}
	target := c.httpURL + "/v1/notifications/" + strconv.FormatUint(id, 10)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := c.httpCli.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if resp.StatusCode == http.StatusNotFound {
		return realtime.ErrNotFound
	}
	return httpResponseError(resp)
}

func httpResponseError(resp *http.Response) error {
	var body struct {
		Error string `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body)
	if body.Error != "" {
		return fmt.Errorf("realtime/client: http %d: %s", resp.StatusCode, body.Error)
	}
	return fmt.Errorf("realtime/client: http %d", resp.StatusCode)
}

func (c *Client) token(ctx context.Context) (string, error) {
	if c.opts.TokenProvider != nil {
		return c.opts.TokenProvider(ctx)
	}
	return c.opts.Token, nil
}

func (c *Client) pushEvent(ev Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.opts.MaxEvents > 0 && len(c.events) >= c.opts.MaxEvents {
		copy(c.events, c.events[1:])
		c.events[len(c.events)-1] = ev
		c.dropped++
		return
	}
	c.events = append(c.events, ev)
}

func (c *Client) sendEnvelope(sock Socket, msgType string, body any) error {
	id := "c-" + strconv.FormatUint(c.reqSeq.Add(1), 10)
	frame, err := realtime.EncodeEnvelope(msgType, id, body)
	if err != nil {
		return err
	}
	return sock.SendText(string(frame))
}

func (c *Client) runLoop(ctx context.Context) {
	defer func() {
		c.mu.Lock()
		c.closed = true
		c.state = StateClosed
		c.sock = nil
		c.mu.Unlock()
		c.wg.Done()
	}()
	backoff := c.opts.InitialBackoff

	for {
		if ctx.Err() != nil {
			return
		}
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return
		}
		c.state = StateConnecting
		c.mu.Unlock()

		token, err := c.token(ctx)
		if err != nil {
			c.pushEvent(Event{Kind: EventError, Err: err})
			if !c.sleepBackoff(ctx, backoff) {
				return
			}
			backoff = min(backoff*2, c.opts.MaxBackoff)
			continue
		}

		sock, err := c.dial(ctx, c.wsURL, dialOptions(token))
		if err != nil {
			c.mu.Lock()
			if !c.closed {
				c.state = StateDisconnected
			}
			c.mu.Unlock()
			if ctx.Err() == nil {
				c.pushEvent(Event{Kind: EventError, Err: err})
			}
			if !c.sleepBackoff(ctx, backoff) {
				return
			}
			backoff = min(backoff*2, c.opts.MaxBackoff)
			continue
		}

		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			_ = sock.Close(wsclient.CloseNormal, "client closed")
			return
		}
		c.sock = sock
		c.mu.Unlock()

		welcomed, stopReconnect := c.pumpSocket(ctx, sock)

		c.mu.Lock()
		if c.sock == sock {
			c.sock = nil
		}
		if stopReconnect || c.closed {
			c.closed = true
			c.state = StateClosed
			c.mu.Unlock()
			c.failAllPending(realtime.ErrClosed)
			return
		}
		c.state = StateDisconnected
		c.mu.Unlock()
		c.failAllPending(errors.New("realtime/client: disconnected"))

		if welcomed {
			backoff = c.opts.InitialBackoff
		}
		if !c.sleepBackoff(ctx, backoff) {
			return
		}
		backoff = min(backoff*2, c.opts.MaxBackoff)
	}
}

func (c *Client) sleepBackoff(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (c *Client) pumpSocket(ctx context.Context, sock Socket) (welcomed bool, stopReconnect bool) {
	ticker := time.NewTicker(c.opts.PollInterval)
	defer ticker.Stop()

	drainIncoming := func() {
		for {
			msg, ok := sock.Recv()
			if !ok {
				return
			}
			if !msg.Text {
				continue
			}
			env, err := realtime.DecodeEnvelope(msg.Data)
			if err != nil {
				c.pushEvent(Event{Kind: EventError, Err: err})
				continue
			}
			if c.handleEnvelope(sock, env) {
				welcomed = true
			}
		}
	}

	for {
		drainIncoming()

		if sock.State() == wsclient.Closed {
			// Drain one final time in case a message arrived right before close.
			drainIncoming()
			code, reason := sock.CloseStatus()
			err := sock.Err()
			// Settle the state before queuing the event, so a game loop that polls EventDisconnected already reads StateClosed for a replaced session, or StateDisconnected otherwise, from State.
			c.mu.Lock()
			if code == realtime.CloseReplaced {
				c.closed = true
				c.state = StateClosed
			} else if !c.closed {
				c.state = StateDisconnected
			}
			c.mu.Unlock()
			c.pushEvent(Event{
				Kind:        EventDisconnected,
				CloseCode:   code,
				CloseReason: reason,
				Err:         err,
			})
			if code == realtime.CloseReplaced {
				return welcomed, true
			}
			return welcomed, false
		}

		select {
		case <-ctx.Done():
			_ = sock.Close(wsclient.CloseNormal, "client closed")
			return welcomed, true
		case <-ticker.C:
		}
	}
}

func (c *Client) handleEnvelope(sock Socket, env realtime.Envelope) bool {
	switch env.Type {
	case realtime.TypeWelcome:
		var body realtime.WelcomeBody
		if err := realtime.DecodeBody(env.Body, &body); err != nil {
			c.pushEvent(Event{Kind: EventError, Err: err})
			return false
		}
		c.mu.Lock()
		if !c.closed {
			c.state = StateConnected
		}
		follows := make([]string, 0, len(c.following))
		for acct := range c.following {
			follows = append(follows, acct)
		}
		slices.Sort(follows)
		hasStatus := c.hasStatus
		status := c.status
		c.mu.Unlock()

		c.pushEvent(Event{
			Kind:      EventConnected,
			Account:   body.Account,
			Device:    body.Device,
			Session:   body.Session,
			MaxFollow: body.MaxFollow,
		})
		if len(follows) > 0 {
			_ = c.sendEnvelope(sock, realtime.TypeFollow, realtime.FollowBody{Accounts: follows})
		}
		if hasStatus {
			_ = c.sendEnvelope(sock, realtime.TypeStatus, realtime.SetStatusBody{Status: status})
		}
		return true

	case realtime.TypeNotification:
		var n realtime.Notification
		if err := realtime.DecodeBody(env.Body, &n); err != nil {
			c.pushEvent(Event{Kind: EventError, Err: err})
			return false
		}
		c.pushEvent(Event{Kind: EventNotification, Notification: &n})

	case realtime.TypeStatus:
		var st realtime.StatusEvent
		if err := realtime.DecodeBody(env.Body, &st); err != nil {
			c.pushEvent(Event{Kind: EventError, Err: err})
			return false
		}
		c.pushEvent(Event{Kind: EventStatus, Status: &st})

	case realtime.TypeError:
		var eb realtime.ErrorBody
		if err := realtime.DecodeBody(env.Body, &eb); err != nil {
			c.pushEvent(Event{Kind: EventError, Err: err})
			return false
		}
		if ch := c.takePending(env.ID); ch != nil {
			ch <- requestResult{err: &ServerError{Code: eb.Code, Message: eb.Message}}
			return false
		}
		c.pushEvent(Event{Kind: EventError, Code: eb.Code, Message: eb.Message})

	case realtime.TypeAck:
		if ch := c.takePending(env.ID); ch != nil {
			var ack realtime.AckBody
			if len(env.Body) > 0 {
				if err := realtime.DecodeBody(env.Body, &ack); err != nil {
					ch <- requestResult{err: err}
					return false
				}
				if !ack.OK {
					ch <- requestResult{err: errors.New("realtime/client: server rejected request")}
					return false
				}
			}
			ch <- requestResult{data: ack.Data}
		}
	}
	return false
}
