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

// DiscoverReflexiveAddr sends RFC 5389 STUN Binding Requests from conn so the returned server-reflexive IP and port match conn's active NAT mapping.
//
// It allocates each configured STUN server a bounded share of cfg.Timeout so an unresponsive first server falls through to subsequent servers even with default settings, filters resolved IPs by conn's IP address family, ignores unrelated or malformed packets arriving on conn while waiting, respects ctx cancellation, and clears conn's read deadline before returning.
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

	sockFamily := socketIPFamily(conn.LocalAddr())

	var lastErr error
	for idx, rawServer := range cfg.Servers {
		if err := opCtx.Err(); err != nil {
			return netip.AddrPort{}, err
		}
		remainingServers := len(cfg.Servers) - idx
		serverBudget := time.Until(deadlineOf(opCtx))
		if remainingServers > 1 && serverBudget > 0 {
			serverBudget = serverBudget / time.Duration(remainingServers)
		}
		if serverBudget <= 0 {
			return netip.AddrPort{}, opCtx.Err()
		}
		serverCtx, serverCancel := context.WithTimeout(opCtx, serverBudget)
		serverAddrs, err := resolveSTUNAddrs(serverCtx, rawServer, sockFamily)
		if err != nil {
			serverCancel()
			lastErr = err
			continue
		}
		for aIdx, serverAddr := range serverAddrs {
			if err := serverCtx.Err(); err != nil {
				lastErr = err
				break
			}
			addrBudget := time.Until(deadlineOf(serverCtx))
			remAddrs := len(serverAddrs) - aIdx
			if remAddrs > 1 && addrBudget > 0 {
				addrBudget = addrBudget / time.Duration(remAddrs)
			}
			addrCtx, addrCancel := context.WithTimeout(serverCtx, addrBudget)
			ap, derr := discoverReflexiveFromServer(addrCtx, conn, serverAddr, retransmit, maxAttempts)
			addrCancel()
			if derr == nil {
				serverCancel()
				return ap, nil
			}
			lastErr = derr
			if opCtx.Err() != nil {
				serverCancel()
				return netip.AddrPort{}, opCtx.Err()
			}
		}
		serverCancel()
	}
	if lastErr == nil || errors.Is(lastErr, context.DeadlineExceeded) {
		if ctx.Err() != nil {
			return netip.AddrPort{}, ctx.Err()
		}
		return netip.AddrPort{}, ErrSTUNTimeout
	}
	return netip.AddrPort{}, lastErr
}

func deadlineOf(ctx context.Context) time.Time {
	dl, ok := ctx.Deadline()
	if !ok {
		return time.Now().Add(defaultSTUNTimeout)
	}
	return dl
}

type stunIPFamily uint8

const (
	stunFamilyAny stunIPFamily = iota
	stunFamilyOnly4
	stunFamilyOnly6
	stunFamilyPrefer6
)

func socketIPFamily(addr stdnet.Addr) stunIPFamily {
	ua, ok := addr.(*stdnet.UDPAddr)
	if !ok || ua == nil {
		return stunFamilyAny
	}
	ap := ua.AddrPort()
	if !ap.IsValid() {
		return stunFamilyAny
	}
	ip := ap.Addr()
	if ip.Is4() || ip.Is4In6() {
		return stunFamilyOnly4
	}
	if ip.Is6() {
		if ip.IsUnspecified() {
			// Dual-stack wildcard "::" accepts IPv6 and typically IPv4-mapped IPv6; prefer IPv6 first.
			return stunFamilyPrefer6
		}
		return stunFamilyOnly6
	}
	return stunFamilyAny
}

func stripSTUNScheme(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 5 && strings.EqualFold(s[:5], "stun:") {
		s = s[5:]
	}
	s = strings.TrimPrefix(s, "//")
	return strings.TrimSpace(s)
}

func resolveSTUNAddrs(ctx context.Context, raw string, fam stunIPFamily) ([]*stdnet.UDPAddr, error) {
	s := stripSTUNScheme(raw)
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
		ip = ip.Unmap()
		if !familyAllows(fam, ip) {
			return nil, fmt.Errorf("net: STUN server %q address family incompatible with local socket", raw)
		}
		ua, rerr := stdnet.ResolveUDPAddr("udp", stdnet.JoinHostPort(ip.String(), port))
		if rerr != nil {
			return nil, rerr
		}
		return []*stdnet.UDPAddr{ua}, nil
	}
	ips, err := stdnet.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		if err == nil {
			err = errors.New("no addresses resolved")
		}
		return nil, fmt.Errorf("net: resolve STUN server %q: %w", raw, err)
	}
	var primary, secondary []*stdnet.UDPAddr
	for _, entry := range ips {
		ip, ok := netip.AddrFromSlice(entry.IP)
		if !ok {
			continue
		}
		ip = ip.Unmap()
		if !familyAllows(fam, ip) {
			continue
		}
		ua, rerr := stdnet.ResolveUDPAddr("udp", stdnet.JoinHostPort(ip.String(), port))
		if rerr != nil {
			continue
		}
		if fam == stunFamilyPrefer6 {
			if ip.Is6() {
				primary = append(primary, ua)
			} else {
				secondary = append(secondary, ua)
			}
		} else {
			primary = append(primary, ua)
		}
	}
	out := append(primary, secondary...)
	if len(out) == 0 {
		return nil, fmt.Errorf("net: resolve STUN server %q: no compatible IP family addresses", raw)
	}
	return out, nil
}

func familyAllows(fam stunIPFamily, ip netip.Addr) bool {
	switch fam {
	case stunFamilyOnly4:
		return ip.Is4()
	case stunFamilyOnly6:
		return ip.Is6()
	default:
		return ip.Is4() || ip.Is6()
	}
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
