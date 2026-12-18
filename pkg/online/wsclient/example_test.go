//go:build !js

package wsclient_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/wsproto"
	"github.com/nsgo-dev/nsgo-game/pkg/online/wsclient"
)

// Dial opens a plain RFC 6455 connection to any WebSocket server; this example runs one in-process httptest server that echoes a text message back.
func ExampleDial() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, brw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = fmt.Fprintf(brw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
			wsproto.AcceptKey(r.Header.Get("Sec-WebSocket-Key")))
		_ = brw.Flush()
		for {
			_, op, payload, _, err := wsproto.ReadFrame(brw.Reader)
			if err != nil {
				return
			}
			switch op {
			case wsproto.OpText, wsproto.OpBinary:
				_ = wsproto.WriteFrame(conn, op, false, payload)
			case wsproto.OpPing:
				_ = wsproto.WriteFrame(conn, wsproto.OpPong, false, payload)
			case wsproto.OpClose:
				_ = wsproto.WriteFrame(conn, wsproto.OpClose, false, payload)
				return
			}
		}
	}))
	defer srv.Close()

	client, err := wsclient.Dial(context.Background(), "ws://"+strings.TrimPrefix(srv.URL, "http://")+"/socket", wsclient.Options{})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = client.Close(wsclient.CloseNormal, "done") }()
	if err := client.SendText("hello"); err != nil {
		fmt.Println(err)
		return
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		if msg, ok := client.Recv(); ok {
			fmt.Println(msg.Text, string(msg.Data))
			return
		}
		if err := client.Err(); err != nil {
			fmt.Println(err)
			return
		}
		if time.Now().After(deadline) {
			fmt.Println("timed out waiting for the echo")
			return
		}
		time.Sleep(time.Millisecond)
	}
	// Output: true hello
}
