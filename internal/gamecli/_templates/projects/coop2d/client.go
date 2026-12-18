package main

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// SessionClient is one player's side of a room over any netplay.Transport: it asks the server for a seat, sends its player's input, and keeps the latest View the server sends. Step it from the game's fixed update.
type SessionClient struct {
	tr     netplay.Transport
	server netplay.PeerID

	mu      sync.Mutex
	code    string
	asked   bool
	you     netplay.PeerID
	seated  bool
	view    View
	hasView bool
	refused Refusal
	// input is the directions the player holds; inputSent is whether the server has them since the client was last seated.
	input     Input
	inputSent bool
}

// NewSessionClient returns a client that joins the room with code over tr, or opens a room when code is empty. server is the server's peer ID: 0 for a WebSocket or UDP client transport, which sends only to its server.
func NewSessionClient(tr netplay.Transport, server netplay.PeerID, code string) *SessionClient {
	return &SessionClient{tr: tr, server: server, code: code}
}

// Step asks for a seat once the transport has its ID, takes what the server sent since the last step, and sends the player's input when it changed or the client was seated again.
func (c *SessionClient) Step() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.asked && c.refused == 0 && c.tr.LocalID() != 0 {
		if err := c.send(encodeHello(hello{create: c.code == "", code: c.code})); err != nil {
			return err
		}
		c.asked = true
	}
	for p, ok := c.tr.Recv(); ok; p, ok = c.tr.Recv() {
		if len(p.Payload) == 0 {
			continue
		}
		switch p.Payload[0] {
		case msgWelcome:
			if w, err := decodeWelcome(p.Payload); err == nil {
				c.code, c.you, c.seated = w.code, w.you, true
				// The server let go of the input when the player dropped, so a seat given back needs it again.
				c.inputSent = false
			}
		case msgRefused:
			if r, err := decodeRefused(p.Payload); err == nil {
				c.refused, c.seated = r, false
			}
		case msgView:
			if v, err := decodeView(p.Payload); err == nil && c.seated && (!c.hasView || v.Tick > c.view.Tick) {
				c.view, c.hasView = v, true
			}
		}
	}
	if c.seated && !c.inputSent {
		if err := c.send(encodeInput(c.input)); err != nil {
			return err
		}
		c.inputSent = true
	}
	return nil
}

// send sends a message to the server on the reliable channel where the transport has one; c.mu is held.
func (c *SessionClient) send(payload []byte) error {
	err := c.tr.Send(c.server, netplay.ChannelReliableOrdered, payload)
	if errors.Is(err, netplay.ErrUnsupportedChannel) {
		err = c.tr.Send(c.server, netplay.ChannelUnreliable, payload)
	}
	return err
}

// SetInput sets the directions the player holds, which the next Step sends when they changed. The server moves the player by them on every tick until they change, and lets go of them when the player drops.
func (c *SessionClient) SetInput(in Input) {
	c.mu.Lock()
	defer c.mu.Unlock()
	in &= inputMask
	if in != c.input {
		c.input, c.inputSent = in, false
	}
}

// Reseat asks for the seat again on the next Step, as after the transport reconnected: the server gives a resumed session its seat back on its own, and the request seats a client that reconnected as a new player or confirms the seat it has.
func (c *SessionClient) Reseat() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked, c.seated = false, false
}

// Code returns the room's code: the one the client was made with, or the one the server opened for it once it is seated.
func (c *SessionClient) Code() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.code
}

// Seated reports whether the server seated the client, and its player's peer ID there.
func (c *SessionClient) Seated() (netplay.PeerID, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.you, c.seated
}

// View returns the latest view of the room, and whether one arrived since the client was seated.
func (c *SessionClient) View() (View, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.view, c.hasView
}

// Refused returns why the server refused the client, or nil.
func (c *SessionClient) Refused() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refused == 0 {
		return nil
	}
	return c.refused
}

// ResumeStore keeps what a client needs to get its seat back after a reload or a restart. core.Storage is one.
type ResumeStore interface {
	GetItem(key string) (string, bool)
	SetItem(key, value string) error
	RemoveItem(key string)
}

// resumeKey is the ResumeStore key of the saved Resume.
const resumeKey = "coop2d.resume"

// Resume is the session a client saves after every welcome: the server, the room and the transport's resume token.
type Resume struct {
	Server string `json:"server"`
	Room   string `json:"room"`
	Token  string `json:"token"`
}

// LoadResume returns the saved session, and whether there is a readable one.
func LoadResume(st ResumeStore) (Resume, bool) {
	raw, ok := st.GetItem(resumeKey)
	if !ok {
		return Resume{}, false
	}
	var r Resume
	if json.Unmarshal([]byte(raw), &r) != nil || r.Server == "" || r.Room == "" {
		return Resume{}, false
	}
	return r, true
}

func saveResume(st ResumeStore, r Resume) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return st.SetItem(resumeKey, string(raw))
}

// Session is a client's connection to a room over WebSocket: it saves its session after every welcome, resumes it after a reload, and reconnects on its own when the connection drops.
type Session struct {
	URL    string
	tr     *netplay.WebSocketTransport
	client *SessionClient
	store  ResumeStore
	saved  Resume
	// forget is set when the saved resume token was invalid, so the next Step removes it from store.
	forget bool

	ctx          context.Context
	cancel       context.CancelFunc
	reconnecting sync.Mutex
	busy         bool
	failed       error
}

// OpenSession connects to the server at url and joins the room with code, or opens a room when code is empty. saved is the session LoadResume read from store. With no code, it rejoins saved's room when saved is for the same server, as after a restart. When saved holds that server and room's resume token, it resumes the saved session, keeping the player's ID and so their seat and state within the server's grace period.
//
// OpenSession blocks while it connects, so a game calls it off the UI goroutine, but it never touches store: core.Storage may only be used on the UI goroutine, so load saved there and step and close the session there, which is where the session uses store.
func OpenSession(url, code string, saved Resume, store ResumeStore) (*Session, error) {
	ours := saved.Server != "" && saved.Server == url
	if ours && code == "" {
		code = saved.Room
	}
	var tr *netplay.WebSocketTransport
	var err error
	forget := false
	if ours && saved.Room == code && saved.Token != "" {
		tr, err = netplay.DialWebSocketResume(url, nil, saved.Token)
		if errors.Is(err, netplay.ErrInvalidResumeToken) {
			forget = true
			saved = Resume{}
			tr, err = netplay.DialWebSocket(url, nil)
		}
	} else {
		tr, err = netplay.DialWebSocket(url, nil)
	}
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Session{URL: url, tr: tr, client: NewSessionClient(tr, 0, code), store: store, saved: saved, forget: forget, ctx: ctx, cancel: cancel}, nil
}

// Client returns the session's room client.
func (s *Session) Client() *SessionClient { return s.client }

// Resumed reports whether the transport resumed the saved session rather than joining anew.
func (s *Session) Resumed() bool { return s.tr.Resumed() }

// Step steps the room client, saves the session after a welcome, forgets it after a refusal or a refused resume token, and starts a reconnect when the connection dropped.
func (s *Session) Step() error {
	if s.forget {
		s.store.RemoveItem(resumeKey)
		s.forget = false
	}
	if err := s.client.Step(); err != nil && !errors.Is(err, netplay.ErrDisconnected) {
		return err
	}
	if s.client.Refused() != nil {
		s.store.RemoveItem(resumeKey)
		return nil
	}
	if _, seated := s.client.Seated(); seated {
		r := Resume{Server: s.URL, Room: s.client.Code(), Token: s.tr.ResumeToken()}
		if r != s.saved && r.Token != "" {
			if err := saveResume(s.store, r); err != nil {
				return err
			}
			s.saved = r
		}
	}
	if s.tr.State() == netplay.ConnDisconnected && !errors.Is(s.tr.Err(), netplay.ErrKicked) && !errors.Is(s.tr.Err(), netplay.ErrRejected) {
		s.reconnect()
	}
	return s.Failed()
}

// reconnect retries the connection off the game's goroutine and asks for the seat again once it is back.
func (s *Session) reconnect() {
	s.reconnecting.Lock()
	defer s.reconnecting.Unlock()
	if s.busy || s.failed != nil || s.ctx.Err() != nil {
		return
	}
	s.busy = true
	go func() {
		sup := &netplay.ReconnectSupervisor{}
		err := sup.Run(s.ctx, func(context.Context) error { return s.tr.Reconnect() })
		if err == nil {
			s.client.Reseat()
		}
		s.reconnecting.Lock()
		s.busy = false
		if err != nil && s.ctx.Err() == nil {
			s.failed = err
		}
		s.reconnecting.Unlock()
	}()
}

// Reconnecting reports whether the session is trying to get its connection back.
func (s *Session) Reconnecting() bool {
	s.reconnecting.Lock()
	defer s.reconnecting.Unlock()
	return s.busy
}

// Failed returns the error that ended reconnecting, or nil.
func (s *Session) Failed() error {
	s.reconnecting.Lock()
	defer s.reconnecting.Unlock()
	return s.failed
}

// Detach stops reconnecting without leaving the room, as when the game's screens go away: the connection ends with the process, and the server holds the seat for the grace period, so the next start resumes it.
func (s *Session) Detach() { s.cancel() }

// Close leaves the room for good: the server frees the seat at once, and the saved session is forgotten.
func (s *Session) Close() error {
	s.cancel()
	s.store.RemoveItem(resumeKey)
	return s.tr.Close()
}
