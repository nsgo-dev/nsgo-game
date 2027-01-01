//go:build !js

package netplay

import (
	stdnet "net"
	"sync"
	"testing"
	"time"
)

// closeAnswerListener runs onAnswer on the connections it accepts each time the server is about to write a close frame.
type closeAnswerListener struct {
	stdnet.Listener
	onAnswer func(c *closeAnswerConn)
}

func (l *closeAnswerListener) Accept() (stdnet.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &closeAnswerConn{Conn: conn, onAnswer: l.onAnswer, closed: make(chan struct{})}, nil
}

type closeAnswerConn struct {
	stdnet.Conn
	onAnswer  func(c *closeAnswerConn)
	closeOnce sync.Once
	closed    chan struct{}
}

func (c *closeAnswerConn) Write(p []byte) (int, error) {
	if len(p) > 0 && p[0] == 0x80|wsOpClose {
		c.onAnswer(c)
	}
	return c.Conn.Write(p)
}

func (c *closeAnswerConn) Close() error {
	c.closeOnce.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

func serveCloseAnswer(t *testing.T, auth Auth, onAnswer func(c *closeAnswerConn)) *WebSocketServer {
	t.Helper()
	ln, err := stdnet.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv, err := ServeWebSocket(&closeAnswerListener{Listener: ln, onAnswer: onAnswer}, 1, auth)
	if err != nil {
		t.Fatalf("ServeWebSocket: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv
}

// A client whose Close has returned may dial again at once, so the server must have given up its MaxActivePerIP slot and its account before it answers the close frame.
func TestWebSocketServerEndsSessionBeforeAnsweringClose(t *testing.T) {
	var url string
	var once sync.Once
	redial := make(chan error, 1)
	srv := serveCloseAnswer(t, Auth{
		PreAuth:        PreAuthLimits{MaxActivePerIP: 1},
		DuplicateLogin: RejectNew,
		Identify:       func(_ PeerID, token []byte) (string, error) { return string(token), nil },
	}, func(*closeAnswerConn) {
		once.Do(func() {
			again, err := DialWebSocket(url, []byte("alice"))
			if err == nil {
				go func() { _ = again.Close() }()
			}
			redial <- err
		})
	})
	url = "ws://" + srv.Addr().String()

	cli, err := DialWebSocket(url, []byte("alice"))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if err := cli.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case err := <-redial:
		if err != nil {
			t.Fatalf("dial while the server answers the close frame: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server never answered the close frame")
	}
}

// The session is over before the answer is written, so Kick and Close no longer reach the connection: the server itself must cut off a client that does not read the answer.
func TestWebSocketServerCutsOffClientThatDoesNotReadCloseAnswer(t *testing.T) {
	cut := make(chan struct{})
	srv := serveCloseAnswer(t, Auth{}, func(c *closeAnswerConn) {
		<-c.closed // as a write to a client that reads nothing would
		close(cut)
	})
	cli, err := DialWebSocket("ws://"+srv.Addr().String(), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if err := writeWSFrame(cli.conn, wsOpClose, true, nil); err != nil {
		t.Fatalf("write close: %v", err)
	}
	select {
	case <-cut:
	case <-time.After(wsWriteTimeout / 2):
		t.Fatal("the server still holds the connection of a client that left")
	}
	_ = cli.Close()
}
