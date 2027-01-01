package realtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/cors"
	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/wsproto"
)

type outboundFrame struct {
	opcode  byte
	payload []byte
}

type wsSession struct {
	id        string
	account   string
	device    string
	conn      net.Conn
	br        *bufio.Reader
	out       chan outboundFrame
	done      chan struct{}
	closeOnce sync.Once
	closed    bool
	closeCode int
	closeMsg  string
	closeMu   sync.Mutex
	dropped   atomic.Uint64
	following map[string]struct{}
}

func newWSSession(id, account, device string, conn net.Conn, br *bufio.Reader, outbox int) *wsSession {
	return &wsSession{
		id:        id,
		account:   account,
		device:    device,
		conn:      conn,
		br:        br,
		out:       make(chan outboundFrame, outbox),
		done:      make(chan struct{}),
		following: make(map[string]struct{}),
	}
}

func (sess *wsSession) enqueueText(payload []byte) {
	select {
	case <-sess.done:
		return
	default:
	}
	select {
	case sess.out <- outboundFrame{opcode: wsproto.OpText, payload: payload}:
	case <-sess.done:
	default:
		sess.dropped.Add(1)
	}
}

func (sess *wsSession) enqueueControl(opcode byte, payload []byte) {
	select {
	case <-sess.done:
		return
	default:
	}
	select {
	case sess.out <- outboundFrame{opcode: opcode, payload: payload}:
	case <-sess.done:
	default:
	}
}

func (sess *wsSession) closeWith(code int, reason string) {
	sess.closeOnce.Do(func() {
		sess.closeMu.Lock()
		sess.closed = true
		sess.closeCode = code
		sess.closeMsg = reason
		// Best-effort unblock any pending ReadFrame immediately while serialized with refreshReadDeadline.
		_ = sess.conn.SetReadDeadline(time.Now())
		sess.closeMu.Unlock()
		close(sess.done)
	})
}

func (sess *wsSession) refreshReadDeadline(d time.Duration) bool {
	sess.closeMu.Lock()
	defer sess.closeMu.Unlock()
	if sess.closed {
		return false
	}
	_ = sess.conn.SetReadDeadline(time.Now().Add(d))
	return true
}

func formatClosePayload(code int, reason string) []byte {
	if code == 0 {
		return nil
	}
	if len(reason) > wsproto.MaxControlPayload-2 {
		reason = reason[:wsproto.MaxControlPayload-2]
	}
	buf := make([]byte, 2+len(reason))
	binary.BigEndian.PutUint16(buf[:2], uint16(code))
	copy(buf[2:], reason)
	return buf
}

// Handler serves the realtime WebSocket endpoint and HTTP persistent
// notification inbox:
//
//	GET    /v1/socket                             -> WebSocket upgrade
//	GET    /v1/notifications?cursor=&limit=       -> {"notifications":[...],"nextCursor":"..."}
//	DELETE /v1/notifications/{id}                 -> 204 No Content
//
// Every endpoint requires a valid account token verified by Config.Verify.
// Native clients pass "Authorization: Bearer <token>". Browser WebSocket
// clients may instead pass the token in Sec-WebSocket-Protocol via
// EncodeAuthSubprotocol ("nsgo-auth.<token>" or "nsgo-auth-b64.<b64>"), while
// negotiating Subprotocol ("nsgo-realtime.v1"). Every HTTP response carries
// Cache-Control: no-store.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/socket", s.handleSocket)
	mux.HandleFunc("GET /v1/notifications", s.handleListNotifications)
	mux.HandleFunc("DELETE /v1/notifications/{id}", s.handleDeleteNotification)
	return cors.Wrap(mux, cors.Policy{
		Origins: s.cfg.AllowedOrigins,
		Methods: []string{http.MethodGet, http.MethodDelete},
		Headers: []string{"Authorization", "Content-Type", "X-Device-ID"},
	})
}

type errorResponse struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
	writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid_token"})
}

func (s *Service) authenticateBearer(r *http.Request) (string, bool) {
	if s.cfg.Verify == nil {
		return "", false
	}
	scheme, tok, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return "", false
	}
	acct, err := s.cfg.Verify(r.Context(), tok)
	if err != nil || ValidateAccount(acct) != nil {
		return "", false
	}
	return acct, true
}

func (s *Service) authenticateSocket(r *http.Request) (account string, selectedProto string, ok bool) {
	var subprotoToken string
	for _, hdr := range r.Header.Values("Sec-WebSocket-Protocol") {
		for _, part := range strings.Split(hdr, ",") {
			p := strings.TrimSpace(part)
			if p == "" {
				continue
			}
			if p == Subprotocol {
				selectedProto = Subprotocol
			} else if subprotoToken == "" {
				if tok, found := ParseAuthSubprotocol(p); found {
					subprotoToken = tok
				}
			}
		}
	}

	if r.Header.Get("Authorization") != "" {
		if acct, ok := s.authenticateBearer(r); ok {
			return acct, selectedProto, true
		}
		return "", "", false
	}
	if s.cfg.Verify == nil || subprotoToken == "" {
		return "", "", false
	}
	acct, err := s.cfg.Verify(r.Context(), subprotoToken)
	if err != nil || ValidateAccount(acct) != nil {
		return "", "", false
	}
	return acct, selectedProto, true
}

func (s *Service) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	account, ok := s.authenticateBearer(r)
	if !ok {
		writeUnauthorized(w)
		return
	}
	q := r.URL.Query()
	cursor := q.Get("cursor")
	limit := DefaultListLimit
	if rawLimit := q.Get("limit"); rawLimit != "" {
		n, err := strconv.Atoi(rawLimit)
		if err != nil || n <= 0 {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
			return
		}
		limit = n
	}
	page, err := s.ListNotifications(r.Context(), account, cursor, limit)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if page.Notifications == nil {
		page.Notifications = []Notification{}
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Service) handleDeleteNotification(w http.ResponseWriter, r *http.Request) {
	account, ok := s.authenticateBearer(r)
	if !ok {
		writeUnauthorized(w)
		return
	}
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil || id == 0 {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
		return
	}
	if err := s.DeleteNotification(r.Context(), account, id); err != nil {
		writeServiceError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidCursor), errors.Is(err, ErrInvalidAccount), errors.Is(err, ErrInvalidNotification):
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
	case errors.Is(err, ErrNotFound):
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "not_found"})
	case errors.Is(err, ErrDuplicateSession):
		writeJSON(w, http.StatusConflict, errorResponse{Error: "duplicate_session"})
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "unavailable"})
	default:
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal"})
	}
}

func headerContainsToken(values []string, token string) bool {
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

func (s *Service) handleSocket(w http.ResponseWriter, r *http.Request) {
	if !s.originAllowed(r.Header.Get("Origin"), r.Host) {
		writeJSON(w, http.StatusForbidden, errorResponse{Error: "forbidden_origin"})
		return
	}
	account, selectedProto, ok := s.authenticateSocket(r)
	if !ok {
		writeUnauthorized(w)
		return
	}
	device := r.URL.Query().Get("device")
	if device == "" {
		device = strings.TrimSpace(r.Header.Get("X-Device-ID"))
	}
	if err := ValidateDevice(device); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
		return
	}
	secKey := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	if secKey == "" ||
		!strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") ||
		!headerContainsToken(r.Header.Values("Connection"), "upgrade") ||
		strings.TrimSpace(r.Header.Get("Sec-WebSocket-Version")) != "13" {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
		return
	}

	s.mu.RLock()
	closed := s.closed
	s.mu.RUnlock()
	if closed {
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "unavailable"})
		return
	}
	if s.cfg.DuplicatePolicy == DuplicateRejectNew && s.hasActiveDeviceSession(account, device) {
		writeJSON(w, http.StatusConflict, errorResponse{Error: "duplicate_session"})
		return
	}

	rc := http.NewResponseController(w)
	conn, brw, err := rc.Hijack()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal"})
		return
	}

	var resp strings.Builder
	resp.WriteString("HTTP/1.1 101 Switching Protocols\r\n")
	resp.WriteString("Upgrade: websocket\r\n")
	resp.WriteString("Connection: Upgrade\r\n")
	resp.WriteString("Sec-WebSocket-Accept: ")
	resp.WriteString(wsproto.AcceptKey(secKey))
	resp.WriteString("\r\n")
	if selectedProto != "" {
		resp.WriteString("Sec-WebSocket-Protocol: ")
		resp.WriteString(selectedProto)
		resp.WriteString("\r\n")
	}
	resp.WriteString("\r\n")

	_ = conn.SetWriteDeadline(time.Now().Add(s.cfg.WriteTimeout))
	if _, err := io.WriteString(conn, resp.String()); err != nil {
		_ = conn.Close()
		return
	}
	_ = conn.SetWriteDeadline(time.Time{})

	sess := newWSSession(s.nextSessionID(), account, device, conn, brw.Reader, s.cfg.OutboxSize)
	// Queue welcome before registration so it is always the first frame sent on the socket.
	if welcomeFrame, err := EncodeEnvelope(TypeWelcome, "", WelcomeBody{
		Account:   account,
		Device:    device,
		Session:   sess.id,
		MaxFollow: s.cfg.MaxFollow,
	}); err == nil {
		sess.enqueueText(welcomeFrame)
	}

	replaced, publishOnline, emitOnline, onlineEv, followers, err := s.registerSession(sess)
	if err != nil {
		code := 1011
		reason := "unavailable"
		if errors.Is(err, ErrDuplicateSession) {
			code = CloseReplaced
			reason = "duplicate session"
		}
		_ = wsproto.WriteFrame(conn, wsproto.OpClose, false, formatClosePayload(code, reason))
		_ = conn.Close()
		return
	}
	defer s.wg.Done()

	if replaced != nil {
		replaced.closeWith(CloseReplaced, "replaced by newer session")
	}

	if emitOnline {
		s.pushStatusToSessions(followers, onlineEv)
		s.mu.RLock()
		listeners := s.statusListenersLocked()
		s.mu.RUnlock()
		notifyStatusListeners(listeners, onlineEv)
	}
	if publishOnline {
		pubCtx, pubCancel := context.WithTimeout(s.baseCtx, 5*time.Second)
		_ = s.bus.Publish(pubCtx, BusEvent{
			V:      ProtocolVersion,
			Kind:   BusEventStatus,
			Origin: s.nodeID,
			Status: &onlineEv,
		})
		pubCancel()
	}
	if s.cfg.DuplicatePolicy == DuplicateReplaceOld {
		kickCtx, kickCancel := context.WithTimeout(s.baseCtx, 5*time.Second)
		_ = s.bus.Publish(kickCtx, BusEvent{
			V:         ProtocolVersion,
			Kind:      BusEventKick,
			Origin:    s.nodeID,
			To:        account,
			Device:    device,
			SessionID: sess.id,
		})
		kickCancel()
	}

	friendCtx, friendCancel := context.WithTimeout(s.baseCtx, 5*time.Second)
	s.autoFollowFriends(friendCtx, sess)
	friendCancel()

	var writerWG sync.WaitGroup
	writerWG.Add(1)
	go func() {
		defer writerWG.Done()
		s.writeLoop(sess)
	}()

	s.readLoop(sess)

	// End the session before answering the client's close frame: the client takes the answer as done and may connect again at once, and DuplicateRejectNew must not refuse it for the session it has just ended.
	publishOffline, emitOffline, offlineEv, offFollowers := s.unregisterSession(sess)
	if emitOffline {
		s.pushStatusToSessions(offFollowers, offlineEv)
		s.mu.RLock()
		listeners := s.statusListenersLocked()
		s.mu.RUnlock()
		notifyStatusListeners(listeners, offlineEv)
	}
	if publishOffline {
		pubCtx, pubCancel := context.WithTimeout(s.baseCtx, 5*time.Second)
		_ = s.bus.Publish(pubCtx, BusEvent{
			V:      ProtocolVersion,
			Kind:   BusEventStatus,
			Origin: s.nodeID,
			Status: &offlineEv,
		})
		pubCancel()
	}

	sess.closeWith(1000, "")
	writerWG.Wait()
	_ = conn.Close()
}

func (s *Service) writeLoop(sess *wsSession) {
	var pingTicker *time.Ticker
	var pingC <-chan time.Time
	if s.cfg.PingInterval > 0 {
		pingTicker = time.NewTicker(s.cfg.PingInterval)
		pingC = pingTicker.C
		defer pingTicker.Stop()
	}

	sendClose := func() {
		sess.closeMu.Lock()
		code, reason := sess.closeCode, sess.closeMsg
		sess.closeMu.Unlock()
		_ = sess.conn.SetWriteDeadline(time.Now().Add(s.cfg.WriteTimeout))
		_ = wsproto.WriteFrame(sess.conn, wsproto.OpClose, false, formatClosePayload(code, reason))
	}

	for {
		select {
		case <-sess.done:
			sendClose()
			return
		default:
		}
		select {
		case frame := <-sess.out:
			_ = sess.conn.SetWriteDeadline(time.Now().Add(s.cfg.WriteTimeout))
			if err := wsproto.WriteFrame(sess.conn, frame.opcode, false, frame.payload); err != nil {
				sess.closeWith(1006, "")
				return
			}
			_ = sess.conn.SetWriteDeadline(time.Time{})
		case <-pingC:
			_ = sess.conn.SetWriteDeadline(time.Now().Add(s.cfg.WriteTimeout))
			if err := wsproto.WriteFrame(sess.conn, wsproto.OpPing, false, nil); err != nil {
				sess.closeWith(1006, "")
				return
			}
			_ = sess.conn.SetWriteDeadline(time.Time{})
		case <-sess.done:
			sendClose()
			return
		}
	}
}

func (s *Service) readLoop(sess *wsSession) {
	var fragBuf bytes.Buffer
	inFrag := false

	for {
		if !sess.refreshReadDeadline(s.cfg.PongTimeout) {
			return
		}
		fin, rsv, op, payload, masked, err := wsproto.ReadFrameLimitRSV(sess.br, MaxClientFrameBytes)
		if err != nil {
			if errors.Is(err, wsproto.ErrPayloadTooLarge) {
				sess.closeWith(1009, "message too large")
			} else if errors.Is(err, wsproto.ErrInvalidPacket) {
				sess.closeWith(1002, "protocol error")
			}
			return
		}
		// RFC 6455 §5.1: every client-to-server frame must be masked, and no extensions are negotiated.
		if !masked || rsv != 0 {
			sess.closeWith(1002, "protocol error")
			return
		}

		switch op {
		case wsproto.OpPing:
			sess.enqueueControl(wsproto.OpPong, payload)
		case wsproto.OpPong:
			// Read deadline already refreshed on next iteration.
		case wsproto.OpClose:
			return // handleSocket answers once the session has ended
		case wsproto.OpBinary:
			sess.closeWith(1003, "text frames only")
			return
		case wsproto.OpText:
			if inFrag {
				sess.closeWith(1002, "unexpected text frame mid-fragment")
				return
			}
			if fin {
				if !utf8.Valid(payload) {
					sess.closeWith(1007, "invalid utf-8")
					return
				}
				s.handleClientText(sess, payload)
			} else {
				fragBuf.Reset()
				fragBuf.Write(payload)
				inFrag = true
			}
		case wsproto.OpContinuation:
			if !inFrag {
				sess.closeWith(1002, "unexpected continuation frame")
				return
			}
			if fragBuf.Len()+len(payload) > MaxClientFrameBytes {
				sess.closeWith(1009, "message too large")
				return
			}
			fragBuf.Write(payload)
			if fin {
				msg := append([]byte(nil), fragBuf.Bytes()...)
				fragBuf.Reset()
				inFrag = false
				if !utf8.Valid(msg) {
					sess.closeWith(1007, "invalid utf-8")
					return
				}
				s.handleClientText(sess, msg)
			}
		default:
			sess.closeWith(1002, "unsupported opcode")
			return
		}
	}
}

func (s *Service) handleClientText(sess *wsSession, payload []byte) {
	env, err := DecodeEnvelope(payload)
	if err != nil {
		s.sendSessionError(sess, "", "invalid_envelope", err.Error())
		return
	}

	switch env.Type {
	case TypePing:
		s.sendSessionAck(sess, env.ID)
	case TypeFollow:
		var body FollowBody
		if err := DecodeBody(env.Body, &body); err != nil {
			s.sendSessionError(sess, env.ID, "bad_request", "invalid follow body")
			return
		}
		if err := s.followSession(sess, body.Accounts); err != nil {
			code := "bad_request"
			if errors.Is(err, ErrFollowLimit) {
				code = "follow_limit"
			}
			s.sendSessionError(sess, env.ID, code, err.Error())
			return
		}
		s.sendSessionAck(sess, env.ID)
	case TypeUnfollow:
		var body FollowBody
		if err := DecodeBody(env.Body, &body); err != nil {
			s.sendSessionError(sess, env.ID, "bad_request", "invalid unfollow body")
			return
		}
		s.unfollowSession(sess, body.Accounts)
		s.sendSessionAck(sess, env.ID)
	case TypeStatus:
		var body SetStatusBody
		if err := DecodeBody(env.Body, &body); err != nil {
			s.sendSessionError(sess, env.ID, "bad_request", "invalid status body")
			return
		}
		stCtx, stCancel := context.WithTimeout(s.baseCtx, 5*time.Second)
		err := s.SetStatus(stCtx, sess.account, body.Status)
		stCancel()
		if err != nil {
			code := "bad_request"
			if errors.Is(err, ErrInvalidStatus) {
				code = "invalid_status"
			}
			s.sendSessionError(sess, env.ID, code, err.Error())
			return
		}
		s.sendSessionAck(sess, env.ID)
	default:
		h := s.getMessageHandler(env.Type)
		if h == nil {
			s.sendSessionError(sess, env.ID, "unknown_type", "unsupported message type")
			return
		}
		hCtx, hCancel := context.WithTimeout(s.baseCtx, 5*time.Second)
		reply, err := h(hCtx, sess.account, env)
		hCancel()
		if err != nil {
			var eb ErrorBody
			if errors.As(err, &eb) && eb.Code != "" {
				s.sendSessionError(sess, env.ID, eb.Code, eb.Message)
			} else {
				s.sendSessionError(sess, env.ID, "bad_request", err.Error())
			}
			return
		}
		s.sendSessionAckData(sess, env.ID, reply)
	}
}

func (s *Service) sendSessionAck(sess *wsSession, id string) {
	if id == "" {
		return
	}
	if frame, err := EncodeEnvelope(TypeAck, id, AckBody{OK: true}); err == nil {
		sess.enqueueText(frame)
	}
}

func (s *Service) sendSessionAckData(sess *wsSession, id string, data any) {
	if id == "" {
		return
	}
	if data == nil {
		s.sendSessionAck(sess, id)
		return
	}
	raw, err := json.Marshal(data)
	if err != nil {
		s.sendSessionError(sess, id, "internal", "failed to encode reply")
		return
	}
	if frame, err := EncodeEnvelope(TypeAck, id, AckBody{OK: true, Data: raw}); err == nil {
		sess.enqueueText(frame)
	}
}

func (s *Service) sendSessionError(sess *wsSession, id, code, msg string) {
	if frame, err := EncodeEnvelope(TypeError, id, ErrorBody{Code: code, Message: msg}); err == nil {
		sess.enqueueText(frame)
	}
}
