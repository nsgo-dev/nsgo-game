package netplay

import (
	"fmt"
	stdnet "net"
	"net/netip"
	"strconv"
	"strings"
)

// AddrReporter is implemented by server transports that know each connected peer's network address: WebSocketServer, UDPServer, WebTransportServer, and UDPTransport, as well as wrappers (ListenServerTransport, Router, SubTransport, and NewCaptureTransport) that forward it to an underlying transport.
//
// RemoteAddr returns the peer's canonical remote address and port (with IPv4-mapped IPv6 addresses unmapped to IPv4 and IPv6 zones stripped), or (netip.AddrPort{}, false) when peer is unknown, disconnected (including inside its grace period), or the transport is closed.
//
// When a WebSocketServer or WebTransportServer resolves a client address from a trusted proxy's Forwarded or X-Forwarded-For header and the header carries no client port, the returned AddrPort has Port() == 0 while Addr() is the resolved client IP.
type AddrReporter interface {
	RemoteAddr(peer PeerID) (netip.AddrPort, bool)
}

// parseTrustedProxies parses IP addresses and CIDR prefixes (such as "127.0.0.1", "10.0.0.0/8", or "fc00::/7") into canonical masked netip.Prefix entries.
// IPv4-mapped IPv6 addresses and /96..128 prefixes are unmapped to IPv4 so dual-stack listeners match consistently.
func parseTrustedProxies(entries []string) ([]netip.Prefix, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	prefixes := make([]netip.Prefix, 0, len(entries))
	for _, raw := range entries {
		if strings.Contains(raw, "/") {
			p, err := netip.ParsePrefix(raw)
			if err != nil {
				return nil, fmt.Errorf("net: invalid trusted proxy %q: %w", raw, err)
			}
			if addr := p.Addr(); addr.Is4In6() && p.Bits() >= 96 {
				p = netip.PrefixFrom(addr.Unmap(), p.Bits()-96)
			}
			prefixes = append(prefixes, p.Masked())
			continue
		}
		addr, err := netip.ParseAddr(raw)
		if err != nil || addr.Zone() != "" {
			return nil, fmt.Errorf("net: invalid trusted proxy %q", raw)
		}
		addr = addr.Unmap()
		prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return prefixes, nil
}

// isTrustedProxy reports whether addr matches any configured trusted proxy prefix.
func isTrustedProxy(prefixes []netip.Prefix, addr netip.Addr) bool {
	if len(prefixes) == 0 || !addr.IsValid() {
		return false
	}
	addr = addr.WithZone("").Unmap()
	for _, p := range prefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// normalizeAddrPort strips any IPv6 zone and unmaps IPv4-mapped IPv6 addresses to IPv4.
func normalizeAddrPort(ap netip.AddrPort) netip.AddrPort {
	if !ap.IsValid() {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(ap.Addr().WithZone("").Unmap(), ap.Port())
}

// addrPortFromNetAddr converts a net.Addr (TCPAddr, UDPAddr, or host:port string) into a canonical netip.AddrPort.
func addrPortFromNetAddr(a stdnet.Addr) netip.AddrPort {
	if a == nil {
		return netip.AddrPort{}
	}
	switch v := a.(type) {
	case *stdnet.TCPAddr:
		if v == nil {
			return netip.AddrPort{}
		}
		return normalizeAddrPort(v.AddrPort())
	case *stdnet.UDPAddr:
		if v == nil {
			return netip.AddrPort{}
		}
		return normalizeAddrPort(v.AddrPort())
	default:
		return parseRemoteAddrPort(a.String())
	}
}

// parseRemoteAddrPort parses a net.Addr string or HTTP RemoteAddr into a canonical netip.AddrPort, stripping any IPv6 zone and unmapping IPv4-mapped IPv6 addresses.
func parseRemoteAddrPort(raw string) netip.AddrPort {
	s := strings.TrimSpace(raw)
	if s == "" {
		return netip.AddrPort{}
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return normalizeAddrPort(ap)
	}
	if host, portStr, err := stdnet.SplitHostPort(s); err == nil {
		if addr, err := netip.ParseAddr(host); err == nil {
			if port, err := strconv.ParseUint(portStr, 10, 16); err == nil {
				return netip.AddrPortFrom(addr.WithZone("").Unmap(), uint16(port))
			}
		}
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = s[1 : len(s)-1]
	}
	if addr, err := netip.ParseAddr(s); err == nil {
		return netip.AddrPortFrom(addr.WithZone("").Unmap(), 0)
	}
	return netip.AddrPort{}
}

// resolveForwardedAddr returns the client's canonical remote address for an HTTP upgrade request.
// Forwarded headers are honored only when trusted is non-empty and the immediate socket peer is in trusted.
// When both headers are present, RFC 7239 Forwarded takes precedence over X-Forwarded-For.
// Walking right-to-left skips configured trusted proxy hops and returns the rightmost untrusted address; malformed headers fail closed to peer.
func resolveForwardedAddr(peer netip.AddrPort, trusted []netip.Prefix, forwarded, xForwardedFor []string) netip.AddrPort {
	peer = normalizeAddrPort(peer)
	if len(trusted) == 0 || !peer.IsValid() || !isTrustedProxy(trusted, peer.Addr()) {
		return peer
	}
	if len(forwarded) > 0 {
		if ap, ok := resolveRFC7239Forwarded(trusted, forwarded); ok {
			return ap
		}
		return peer
	}
	if len(xForwardedFor) > 0 {
		if ap, ok := resolveXForwardedFor(trusted, xForwardedFor); ok {
			return ap
		}
		return peer
	}
	return peer
}

// resolveXForwardedFor walks X-Forwarded-For header values right-to-left, skipping trusted proxies and returning the rightmost untrusted client address (or the leftmost trusted hop if every hop is trusted).
func resolveXForwardedFor(trusted []netip.Prefix, values []string) (netip.AddrPort, bool) {
	var leftmostTrusted netip.AddrPort
	for i := len(values) - 1; i >= 0; i-- {
		parts := strings.Split(values[i], ",")
		for j := len(parts) - 1; j >= 0; j-- {
			ap, ok := parseForwardedNode(parts[j])
			if !ok {
				return netip.AddrPort{}, false
			}
			if !isTrustedProxy(trusted, ap.Addr()) {
				return ap, true
			}
			leftmostTrusted = ap
		}
	}
	if leftmostTrusted.IsValid() {
		return leftmostTrusted, true
	}
	return netip.AddrPort{}, false
}

// resolveRFC7239Forwarded walks RFC 7239 Forwarded header values right-to-left, extracting each element's for= node, skipping trusted proxies, and returning the rightmost untrusted client address (or the leftmost trusted hop if every hop is trusted).
func resolveRFC7239Forwarded(trusted []netip.Prefix, values []string) (netip.AddrPort, bool) {
	var leftmostTrusted netip.AddrPort
	for i := len(values) - 1; i >= 0; i-- {
		elems, ok := splitForwardedQuoted(values[i], ',')
		if !ok || len(elems) == 0 {
			return netip.AddrPort{}, false
		}
		for j := len(elems) - 1; j >= 0; j-- {
			node, ok := extractForwardedFor(elems[j])
			if !ok {
				return netip.AddrPort{}, false
			}
			ap, ok := parseForwardedNode(node)
			if !ok {
				return netip.AddrPort{}, false
			}
			if !isTrustedProxy(trusted, ap.Addr()) {
				return ap, true
			}
			leftmostTrusted = ap
		}
	}
	if leftmostTrusted.IsValid() {
		return leftmostTrusted, true
	}
	return netip.AddrPort{}, false
}

// splitForwardedQuoted splits s on sep outside double-quoted strings, honoring backslash escapes inside quotes.
// It returns false on an unclosed quote or trailing backslash.
func splitForwardedQuoted(s string, sep byte) ([]string, bool) {
	var parts []string
	start := 0
	inQuotes := false
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escaped {
			escaped = false
			continue
		}
		if inQuotes {
			if c == '\\' {
				escaped = true
			} else if c == '"' {
				inQuotes = false
			}
			continue
		}
		if c == '"' {
			inQuotes = true
			continue
		}
		if c == sep {
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	if inQuotes || escaped {
		return nil, false
	}
	parts = append(parts, s[start:])
	return parts, true
}

// extractForwardedFor parses one RFC 7239 forwarded-element (semicolon-separated key=value pairs) and returns the unquoted value of its "for" parameter.
// Missing or duplicate "for" parameters, or malformed syntax, return ("", false).
func extractForwardedFor(elem string) (string, bool) {
	elem = strings.TrimSpace(elem)
	if elem == "" {
		return "", false
	}
	params, ok := splitForwardedQuoted(elem, ';')
	if !ok {
		return "", false
	}
	var forVal string
	hasFor := false
	for _, rawParam := range params {
		param := strings.TrimSpace(rawParam)
		if param == "" {
			return "", false
		}
		eq := strings.IndexByte(param, '=')
		if eq <= 0 {
			return "", false
		}
		key := param[:eq]
		if strings.ContainsAny(key, " \t\"") {
			return "", false
		}
		val, ok := parseForwardedParamValue(param[eq+1:])
		if !ok {
			return "", false
		}
		if strings.EqualFold(key, "for") {
			if hasFor {
				return "", false
			}
			forVal = val
			hasFor = true
		}
	}
	return forVal, hasFor
}

// parseForwardedParamValue parses a single RFC 7239 parameter value (either a quoted-string or an unquoted token).
func parseForwardedParamValue(raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	if raw[0] == '"' {
		if len(raw) < 2 || raw[len(raw)-1] != '"' {
			return "", false
		}
		var b strings.Builder
		b.Grow(len(raw) - 2)
		escaped := false
		for i := 1; i < len(raw)-1; i++ {
			c := raw[i]
			if escaped {
				b.WriteByte(c)
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == '"' {
				return "", false
			}
			b.WriteByte(c)
		}
		if escaped {
			return "", false
		}
		return b.String(), true
	}
	if strings.ContainsAny(raw, " \t\"") {
		return "", false
	}
	return raw, true
}

// parseForwardedNode parses a forwarded client node (IPv4, IPv6, bracketed IPv6, IPv4:port, or [IPv6]:port) into a canonical netip.AddrPort.
// Zoned IPv6 addresses, obfuscated identifiers ("_..."), "unknown", and hostnames are rejected.
func parseForwardedNode(raw string) (netip.AddrPort, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsRune(s, '%') {
		return netip.AddrPort{}, false
	}
	if addr, err := netip.ParseAddr(s); err == nil {
		return netip.AddrPortFrom(addr.Unmap(), 0), true
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		if addr, err := netip.ParseAddr(s[1 : len(s)-1]); err == nil && addr.Is6() {
			return netip.AddrPortFrom(addr.Unmap(), 0), true
		}
		return netip.AddrPort{}, false
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port()), true
	}
	return netip.AddrPort{}, false
}
