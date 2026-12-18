//go:build !js

package netplay_test

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// A client connected before StopAccepting keeps its session and exchanges packets afterwards, while a new client is refused because the listener is closed.
func TestServeWebSocketStopAcceptingKeepsSessions(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := netplay.ServeWebSocket(ln, 0, netplay.Auth{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close() }()
	if srv.Addr().String() != ln.Addr().String() {
		t.Fatalf("Addr = %s, want %s", srv.Addr(), ln.Addr())
	}
	if srv.LocalID() != 1 {
		t.Fatalf("LocalID = %d, want the default server ID 1", srv.LocalID())
	}

	url := "ws://" + srv.Addr().String() + "/game"
	cli, err := netplay.DialWebSocket(url, nil)
	if err != nil {
		t.Fatalf("DialWebSocket: %v", err)
	}
	defer func() { _ = cli.Close() }()
	waitPeers(t, srv, 1, 2*time.Second)

	if err := srv.StopAccepting(); err != nil {
		t.Fatalf("StopAccepting: %v", err)
	}
	if err := srv.StopAccepting(); err != nil {
		t.Fatalf("second StopAccepting: %v", err)
	}
	if late, err := netplay.DialWebSocket(url, nil); err == nil {
		_ = late.Close()
		t.Fatal("DialWebSocket succeeded after StopAccepting")
	}

	want := []byte("still-here")
	if err := cli.Send(1, netplay.ChannelReliableOrdered, want); err != nil {
		t.Fatalf("cli.Send: %v", err)
	}
	if pkt := waitPacket(t, srv, 2*time.Second); pkt.From != cli.LocalID() || !bytes.Equal(pkt.Payload, want) {
		t.Fatalf("client->server after StopAccepting: from=%d payload=%q", pkt.From, pkt.Payload)
	}
	if err := srv.Send(cli.LocalID(), netplay.ChannelReliableOrdered, want); err != nil {
		t.Fatalf("srv.Send: %v", err)
	}
	if pkt := waitPacket(t, cli, 2*time.Second); !bytes.Equal(pkt.Payload, want) {
		t.Fatalf("server->client after StopAccepting: payload=%q", pkt.Payload)
	}

	if err := srv.Close(); err != nil {
		t.Fatalf("Close after StopAccepting: %v", err)
	}
}

func TestServeWebSocketRejectsNilListener(t *testing.T) {
	if _, err := netplay.ServeWebSocket(nil, 1, netplay.Auth{}); err == nil {
		t.Fatal("nil listener accepted")
	}
	if _, err := netplay.ServeWebSocketWith(nil, 1, netplay.Auth{}, netplay.WebSocketOptions{}); err == nil {
		t.Fatal("nil listener accepted by ServeWebSocketWith")
	}
}

func TestServeWebSocketWithTLSAndOrigins(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tlsCfg := selfSignedTLS(t)
	srv, err := netplay.ServeWebSocketWith(ln, 0, netplay.Auth{}, netplay.WebSocketOptions{
		TLS:            tlsCfg,
		AllowedOrigins: []string{"https://allowed.example"},
	})
	if err != nil {
		_ = ln.Close()
		t.Fatal(err)
	}
	defer func() { _ = srv.Close() }()

	if srv.LocalID() != 1 {
		t.Fatalf("LocalID = %d, want 1", srv.LocalID())
	}
	if status := upgradeStatus(t, srv.Addr().String(), "https://allowed.example", tlsCfg); status != http.StatusSwitchingProtocols {
		t.Fatalf("allowed origin status = %d, want 101", status)
	}
	if status := upgradeStatus(t, srv.Addr().String(), "https://evil.example", tlsCfg); status != http.StatusForbidden {
		t.Fatalf("disallowed origin status = %d, want 403", status)
	}
	if err := srv.StopAccepting(); err != nil {
		t.Fatalf("StopAccepting: %v", err)
	}
	if err := srv.Close(); err != nil {
		t.Fatalf("Close after StopAccepting: %v", err)
	}

	// Malformed origin is rejected at startup.
	badLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = badLn.Close() }()
	if _, err := netplay.ServeWebSocketWith(badLn, 1, netplay.Auth{}, netplay.WebSocketOptions{
		AllowedOrigins: []string{"https://allowed.example/path"},
	}); err == nil {
		t.Fatal("malformed origin accepted by ServeWebSocketWith")
	}
}

func TestNewUDPServerUsesCallerPacketConn(t *testing.T) {
	if _, err := netplay.NewUDPServer(nil, 1, netplay.Auth{}); err == nil {
		t.Fatal("nil PacketConn accepted by NewUDPServer")
	}

	badKey, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pcBad, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pcBad.Close() }()
	if _, err := netplay.NewUDPServer(pcBad, 1, netplay.Auth{StaticKey: badKey}); !errors.Is(err, netplay.ErrInvalidKey) {
		t.Fatalf("NewUDPServer with P256 key = %v, want ErrInvalidKey", err)
	}

	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := netplay.NewUDPServer(pc, 0, netplay.Auth{})
	if err != nil {
		_ = pc.Close()
		t.Fatal(err)
	}
	defer func() { _ = srv.Close() }()

	if srv.Addr().String() != pc.LocalAddr().String() {
		t.Fatalf("Addr = %s, want %s", srv.Addr(), pc.LocalAddr())
	}
	if srv.LocalID() != 1 {
		t.Fatalf("LocalID = %d, want 1", srv.LocalID())
	}

	cli, err := netplay.DialUDP(srv.Addr().String(), srv.PublicKey(), nil)
	if err != nil {
		t.Fatalf("DialUDP: %v", err)
	}
	defer func() { _ = cli.Close() }()
	waitPeers(t, srv, 1, 2*time.Second)

	want := []byte("caller-udp-socket")
	if err := cli.Send(1, netplay.ChannelReliableOrdered, want); err != nil {
		t.Fatalf("cli.Send: %v", err)
	}
	if pkt := waitPacket(t, srv, 2*time.Second); pkt.From != cli.LocalID() || !bytes.Equal(pkt.Payload, want) {
		t.Fatalf("client->server: from=%d payload=%q", pkt.From, pkt.Payload)
	}
	if err := srv.Send(cli.LocalID(), netplay.ChannelReliableOrdered, want); err != nil {
		t.Fatalf("srv.Send: %v", err)
	}
	if pkt := waitPacket(t, cli, 2*time.Second); !bytes.Equal(pkt.Payload, want) {
		t.Fatalf("server->client: payload=%q", pkt.Payload)
	}

	if err := srv.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Close took ownership of pc, so writing to pc now fails.
	if _, err := pc.WriteTo([]byte("x"), pc.LocalAddr()); err == nil {
		t.Fatal("PacketConn still open after UDPServer.Close")
	}
}
