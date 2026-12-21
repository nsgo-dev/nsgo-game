//go:build !js

package netplay

import (
	"context"
	"errors"
	"fmt"
	stdnet "net"
	"net/netip"
	"strings"
	"time"
)

const (
	defaultSTUNTimeout    = 3 * time.Second
	defaultSTUNRetransmit = 250 * time.Millisecond
	defaultSTUNAttempts   = 5
	stunMaxBackoff        = 2 * time.Second
)

// STUNConfig configures RFC 5389 STUN reflexive-address discovery over a bound UDP socket.
type STUNConfig struct {
	// Servers lists STUN server endpoints as "host:port" or "stun:host:port" (default port 3478 when omitted).
	Servers []string
	// Timeout bounds the entire discovery operation; zero uses 3 seconds.
	Timeout time.Duration
	// RetransmitInterval is the initial RFC 5389 §7.2.1 retransmission timeout before exponential backoff; zero uses 250ms.
	RetransmitInterval time.Duration
	// MaxAttempts caps Binding Request transmissions per server; zero uses 5.
	MaxAttempts int
}

// DiscoverReflexiveAddr sends RFC 5389 STUN Binding Requests from conn so the returned server-reflexive IP and port match conn's active NAT mapping.
//
// It tries each configured STUN server in order with exponential retransmission backoff, ignores unrelated or malformed packets arriving on conn while waiting, respects ctx cancellation, and clears conn's read deadline before returning.
func DiscoverReflexiveAddr(ctx context.Context, conn stdnet.PacketConn, cfg STUNConfig) (netip.AddrPort, error) {
	if conn == nil {
		return netip.AddrPort{}, errors.New("net: STUN discovery requires a non-nil PacketConn")
	}
	if len(cfg.Servers) == 0 {
		return netip.AddrPort{}, errors.New("net: STUN discovery requires at least one server")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultSTUNTimeout
	}
	retransmit := cfg.RetransmitInterval
	if retransmit <= 0 {
		retransmit = defaultSTUNRetransmit
	}
	maxAttempts := cfg.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = defaultSTUNAttempts
	}

	opCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	defer func() { _ = conn.SetReadDeadline(time.Time{}) }()

	var lastErr error
	for _, rawServer := range cfg.Servers {
		if err := opCtx.Err(); err != nil {
			return netip.AddrPort{}, err
		}
		serverAddr, err := resolveSTUNAddr(opCtx, rawServer)
		if err != nil {
			lastErr = err
			continue
		}
		ap, err := discoverReflexiveFromServer(opCtx, conn, serverAddr, retransmit, maxAttempts)
		if err == nil {
			return ap, nil
		}
		lastErr = err
		if opCtx.Err() != nil {
			return netip.AddrPort{}, opCtx.Err()
		}
	}
	if lastErr == nil {
		lastErr = ErrSTUNTimeout
	}
	return netip.AddrPort{}, lastErr
}

func resolveSTUNAddr(ctx context.Context, raw string) (*stdnet.UDPAddr, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "stun:")
	s = strings.TrimPrefix(s, "//")
	if s == "" {
		return nil, errors.New("net: empty STUN server address")
	}
	host, port, err := stdnet.SplitHostPort(s)
	if err != nil {
		// Allow bare host or IPv6 literal without port, defaulting to RFC 5389 port 3478.
		host = strings.Trim(s, "[]")
		port = "3478"
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return stdnet.ResolveUDPAddr("udp", stdnet.JoinHostPort(ip.String(), port))
	}
	ips, err := stdnet.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		if err == nil {
			err = errors.New("no addresses resolved")
		}
		return nil, fmt.Errorf("net: resolve STUN server %q: %w", raw, err)
	}
	return stdnet.ResolveUDPAddr("udp", stdnet.JoinHostPort(ips[0].IP.String(), port))
}

func discoverReflexiveFromServer(ctx context.Context, conn stdnet.PacketConn, server *stdnet.UDPAddr, initialRTO time.Duration, maxAttempts int) (netip.AddrPort, error) {
	txID := NewSTUNTransactionID()
	req := EncodeSTUNBindingRequest(txID)
	buf := make([]byte, stunMaxPacketSize)
	rto := initialRTO

	for attempt := range maxAttempts {
		if err := ctx.Err(); err != nil {
			return netip.AddrPort{}, err
		}
		if _, err := conn.WriteTo(req, server); err != nil {
			return netip.AddrPort{}, fmt.Errorf("net: send STUN request: %w", err)
		}

		waitUntil := time.Now().Add(rto)
		if dl, ok := ctx.Deadline(); ok && dl.Before(waitUntil) {
			waitUntil = dl
		}
		for {
			if err := ctx.Err(); err != nil {
				return netip.AddrPort{}, err
			}
			now := time.Now()
			if !now.Before(waitUntil) {
				break
			}
			// Cap each read slice so ctx cancellation is noticed promptly even if the caller cancels mid-wait.
			sliceEnd := now.Add(50 * time.Millisecond)
			if waitUntil.Before(sliceEnd) {
				sliceEnd = waitUntil
			}
			if err := conn.SetReadDeadline(sliceEnd); err != nil {
				return netip.AddrPort{}, err
			}
			n, _, err := conn.ReadFrom(buf)
			if err != nil {
				if udpReadRetry(err) {
					continue
				}
				return netip.AddrPort{}, err
			}
			if !IsSTUNPacket(buf[:n]) {
				continue
			}
			ap, decErr := DecodeSTUNBindingResponse(buf[:n], txID)
			if decErr == nil {
				return ap, nil
			}
			var stunErr *STUNError
			if errors.As(decErr, &stunErr) {
				return netip.AddrPort{}, stunErr
			}
			// Ignore mismatched transaction IDs or corrupted/unrelated STUN datagrams and keep waiting.
		}
		if attempt+1 < maxAttempts {
			rto = min(rto*2, stunMaxBackoff)
		}
	}
	return netip.AddrPort{}, ErrSTUNTimeout
}
