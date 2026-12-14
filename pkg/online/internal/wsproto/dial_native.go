//go:build !js

package wsproto

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// AwaitCloseReply waits until readDone closes, which the endpoint's read loop does once the peer answers its close frame or the connection ends, or until timeout passes. Both native clients and the WebSocket server call it after writing their close frame (and, on the server, half-closing the write side) before closing the socket, per RFC 6455 §7.1.1: closing the socket with the peer's frames unread makes the kernel reset the connection, which can discard the unread close frame on Windows or turn a clean leave into a drop. A nil readDone returns at once.
func AwaitCloseReply(readDone <-chan struct{}, timeout time.Duration) {
	if readDone == nil {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-readDone:
	case <-timer.C:
	}
}

// HostPort joins the URL's host and port, defaulting by scheme and keeping IPv6 literals bracketed; checking for a colon cannot tell a port from an IPv6 address (#546).
func HostPort(u *url.URL) (string, error) {
	host := u.Hostname()
	if host == "" {
		return "", errors.New("net: websocket url has no host")
	}
	port := u.Port()
	if port == "" {
		switch u.Scheme {
		case "ws":
			port = "80"
		case "wss":
			port = "443"
		default:
			return "", fmt.Errorf("net: unsupported websocket scheme %q", u.Scheme)
		}
	}
	return net.JoinHostPort(host, port), nil
}

// reservedHeader reports whether ClientUpgrade writes the named request header itself, so an entry of header that names it is skipped: the handshake's own headers and every Sec-WebSocket-* key.
func reservedHeader(lower string) bool {
	return lower == "host" || lower == "upgrade" || lower == "connection" || strings.HasPrefix(lower, "sec-websocket-")
}

// ClientUpgrade writes the RFC 6455 opening handshake for u to w and validates the server's response read from br, returning the subprotocol the server selected, or "" for none. header carries extra request headers, such as Authorization; entries naming a header the handshake writes itself are skipped. A server that answers a subprotocol the client did not offer is a protocol error.
func ClientUpgrade(w io.Writer, br *bufio.Reader, u *url.URL, header http.Header, protocols []string) (string, error) {
	proto, _, err := ClientUpgradeWithExtensions(w, br, u, header, protocols, nil)
	return proto, err
}

// ClientUpgradeWithExtensions is ClientUpgrade with optional Sec-WebSocket-Extensions offers, returning both the selected subprotocol and any Sec-WebSocket-Extensions header values from the server's 101 response.
func ClientUpgradeWithExtensions(w io.Writer, br *bufio.Reader, u *url.URL, header http.Header, protocols []string, extensions []string) (string, []string, error) {
	var keyBytes [16]byte
	_, _ = rand.Read(keyBytes[:]) // crypto/rand.Read never fails since Go 1.24
	secKey := base64.StdEncoding.EncodeToString(keyBytes[:])

	path := u.RequestURI()
	if path == "" {
		path = "/"
	}

	var reqBuf strings.Builder
	fmt.Fprintf(&reqBuf, "GET %s HTTP/1.1\r\n", path)
	fmt.Fprintf(&reqBuf, "Host: %s\r\n", u.Host)
	reqBuf.WriteString("Upgrade: websocket\r\n")
	reqBuf.WriteString("Connection: Upgrade\r\n")
	fmt.Fprintf(&reqBuf, "Sec-WebSocket-Key: %s\r\n", secKey)
	reqBuf.WriteString("Sec-WebSocket-Version: 13\r\n")
	if len(protocols) > 0 {
		for _, p := range protocols {
			if p == "" || strings.ContainsAny(p, ",\r\n") {
				return "", nil, fmt.Errorf("net: websocket subprotocol %q is not a valid token", p)
			}
		}
		fmt.Fprintf(&reqBuf, "Sec-WebSocket-Protocol: %s\r\n", strings.Join(protocols, ", "))
	}
	if len(extensions) > 0 {
		for _, ext := range extensions {
			if strings.TrimSpace(ext) == "" || strings.ContainsAny(ext, "\r\n") {
				return "", nil, fmt.Errorf("net: websocket extension %q is invalid", ext)
			}
		}
		fmt.Fprintf(&reqBuf, "Sec-WebSocket-Extensions: %s\r\n", strings.Join(extensions, ", "))
	}
	for _, name := range slices.Sorted(maps.Keys(header)) {
		if reservedHeader(strings.ToLower(name)) {
			continue
		}
		if strings.ContainsAny(name, "\r\n") {
			return "", nil, fmt.Errorf("net: websocket handshake header %q holds a newline", name)
		}
		for _, value := range header[name] {
			if strings.ContainsAny(value, "\r\n") {
				return "", nil, fmt.Errorf("net: websocket handshake header %q holds a newline", name)
			}
			fmt.Fprintf(&reqBuf, "%s: %s\r\n", name, value)
		}
	}
	reqBuf.WriteString("\r\n")

	if _, err := io.WriteString(w, reqBuf.String()); err != nil {
		return "", nil, err
	}

	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		return "", nil, fmt.Errorf("net: websocket handshake read: %w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		return "", nil, fmt.Errorf("net: websocket upgrade rejected with status %d", resp.StatusCode)
	}
	if strings.TrimSpace(resp.Header.Get("Sec-WebSocket-Accept")) != AcceptKey(secKey) {
		return "", nil, errors.New("net: websocket invalid Sec-WebSocket-Accept")
	}
	proto := strings.TrimSpace(resp.Header.Get("Sec-WebSocket-Protocol"))
	if proto != "" && !slices.Contains(protocols, proto) {
		return "", nil, fmt.Errorf("net: websocket server selected unrequested subprotocol %q", proto)
	}
	return proto, resp.Header.Values("Sec-WebSocket-Extensions"), nil
}
