package netplay

import (
	stdnet "net"
	"net/netip"
	"testing"
)

type stubNetAddr struct{ s string }

func (a stubNetAddr) Network() string { return "stub" }
func (a stubNetAddr) String() string  { return a.s }

func TestParseTrustedProxies(t *testing.T) {
	t.Run("valid entries and canonicalization", func(t *testing.T) {
		prefixes, err := parseTrustedProxies([]string{
			"127.0.0.1",
			"10.0.0.0/8",
			"::1",
			"fc00::/7",
			"::ffff:192.168.1.5",
			"::ffff:172.16.0.0/108",
		})
		if err != nil {
			t.Fatalf("parseTrustedProxies: %v", err)
		}
		if len(prefixes) != 6 {
			t.Fatalf("len(prefixes) = %d, want 6", len(prefixes))
		}
		for _, ip := range []string{
			"127.0.0.1",
			"::ffff:127.0.0.1",
			"10.42.0.9",
			"::1",
			"fd12:3456::1",
			"192.168.1.5",
			"172.16.9.8",
		} {
			addr := netip.MustParseAddr(ip)
			if !isTrustedProxy(prefixes, addr) {
				t.Errorf("isTrustedProxy(%s) = false, want true", ip)
			}
		}
		for _, ip := range []string{"203.0.113.10", "172.32.0.1", "2001:db8::1"} {
			addr := netip.MustParseAddr(ip)
			if isTrustedProxy(prefixes, addr) {
				t.Errorf("isTrustedProxy(%s) = true, want false", ip)
			}
		}
	})

	bad := map[string][]string{
		"empty entry":     {""},
		"whitespace only": {"  "},
		"invalid ip":      {"not-an-ip"},
		"invalid cidr":    {"10.0.0.0/99"},
		"ip with port":    {"127.0.0.1:8080"},
		"ipv6 with zone":  {"fe80::1%eth0"},
		"cidr with zone":  {"fe80::1%eth0/64"},
		"padded ip":       {" 127.0.0.1 "},
	}
	for name, entries := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := parseTrustedProxies(entries); err == nil {
				t.Fatalf("parseTrustedProxies(%q) succeeded, want error", entries)
			}
			if err := validateAuth(Auth{TrustedProxies: entries}); err == nil {
				t.Fatalf("validateAuth(%q) succeeded, want error", entries)
			}
		})
	}
}

func TestAddrPortFromNetAddr(t *testing.T) {
	cases := []struct {
		name string
		in   stdnet.Addr
		want netip.AddrPort
	}{
		{
			name: "nil",
			in:   nil,
			want: netip.AddrPort{},
		},
		{
			name: "nil TCPAddr",
			in:   (*stdnet.TCPAddr)(nil),
			want: netip.AddrPort{},
		},
		{
			name: "nil UDPAddr",
			in:   (*stdnet.UDPAddr)(nil),
			want: netip.AddrPort{},
		},
		{
			name: "TCPAddr IPv4",
			in:   &stdnet.TCPAddr{IP: stdnet.IPv4(198, 51, 100, 7), Port: 41234},
			want: netip.MustParseAddrPort("198.51.100.7:41234"),
		},
		{
			name: "UDPAddr IPv4-mapped IPv6 unmapped",
			in:   &stdnet.UDPAddr{IP: stdnet.ParseIP("::ffff:203.0.113.9"), Port: 51000},
			want: netip.MustParseAddrPort("203.0.113.9:51000"),
		},
		{
			name: "TCPAddr IPv6 with zone stripped",
			in:   &stdnet.TCPAddr{IP: stdnet.ParseIP("fe80::1"), Port: 443, Zone: "en0"},
			want: netip.MustParseAddrPort("[fe80::1]:443"),
		},
		{
			name: "stub host:port string",
			in:   stubNetAddr{"[2001:db8::5]:9999"},
			want: netip.MustParseAddrPort("[2001:db8::5]:9999"),
		},
		{
			name: "stub zoned IPv6 string",
			in:   stubNetAddr{"[fe80::2%eth0]:8080"},
			want: netip.MustParseAddrPort("[fe80::2]:8080"),
		},
		{
			name: "stub bare bracketed IPv6",
			in:   stubNetAddr{"[2001:db8::9]"},
			want: netip.MustParseAddrPort("[2001:db8::9]:0"),
		},
		{
			name: "unparsable pipe addr",
			in:   stubNetAddr{"pipe"},
			want: netip.AddrPort{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := addrPortFromNetAddr(tc.in); got != tc.want {
				t.Fatalf("addrPortFromNetAddr(%v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestResolveForwardedAddr(t *testing.T) {
	trusted, err := parseTrustedProxies([]string{"127.0.0.1", "10.0.0.0/8", "fc00::/7", "fe80::/10"})
	if err != nil {
		t.Fatal(err)
	}
	directPeer := netip.MustParseAddrPort("198.51.100.20:55555")
	proxyPeer := netip.MustParseAddrPort("127.0.0.1:43210")
	v4In6Proxy := netip.MustParseAddrPort("[::ffff:127.0.0.1]:43210")
	zonedProxy := parseRemoteAddrPort("[fe80::1%eth0]:43210")

	cases := []struct {
		name      string
		peer      netip.AddrPort
		proxies   []netip.Prefix
		forwarded []string
		xff       []string
		want      netip.AddrPort
	}{
		{
			name:      "no trusted proxies ignores XFF and Forwarded",
			peer:      proxyPeer,
			proxies:   nil,
			forwarded: []string{"for=203.0.113.10"},
			xff:       []string{"203.0.113.11"},
			want:      proxyPeer,
		},
		{
			name:      "untrusted immediate peer ignores XFF and Forwarded",
			peer:      directPeer,
			proxies:   trusted,
			forwarded: []string{"for=203.0.113.10"},
			xff:       []string{"203.0.113.11"},
			want:      directPeer,
		},
		{
			name:    "trusted proxy with no headers returns peer",
			peer:    proxyPeer,
			proxies: trusted,
			want:    proxyPeer,
		},
		{
			name:    "XFF single IPv4",
			peer:    proxyPeer,
			proxies: trusted,
			xff:     []string{"203.0.113.42"},
			want:    netip.MustParseAddrPort("203.0.113.42:0"),
		},
		{
			name:    "XFF single IPv6",
			peer:    proxyPeer,
			proxies: trusted,
			xff:     []string{"2001:db8::cafe"},
			want:    netip.MustParseAddrPort("[2001:db8::cafe]:0"),
		},
		{
			name:    "XFF with port preserves port",
			peer:    proxyPeer,
			proxies: trusted,
			xff:     []string{"203.0.113.42:51234"},
			want:    netip.MustParseAddrPort("203.0.113.42:51234"),
		},
		{
			name:    "XFF IPv4-mapped IPv6 unmapped",
			peer:    proxyPeer,
			proxies: trusted,
			xff:     []string{"::ffff:203.0.113.42"},
			want:    netip.MustParseAddrPort("203.0.113.42:0"),
		},
		{
			name:    "XFF dual-stack mapped proxy matches IPv4 CIDR",
			peer:    v4In6Proxy,
			proxies: trusted,
			xff:     []string{"203.0.113.42"},
			want:    netip.MustParseAddrPort("203.0.113.42:0"),
		},
		{
			name:    "XFF zoned link-local IPv6 proxy matches fe80::/10",
			peer:    zonedProxy,
			proxies: trusted,
			xff:     []string{"203.0.113.42"},
			want:    netip.MustParseAddrPort("203.0.113.42:0"),
		},
		{
			name:    "XFF right-to-left ignores spoofed leftmost entries",
			peer:    proxyPeer,
			proxies: trusted,
			xff:     []string{"1.1.1.1, 203.0.113.50, 10.1.2.3, 127.0.0.1"},
			want:    netip.MustParseAddrPort("203.0.113.50:0"),
		},
		{
			name:    "XFF right-to-left ignores garbage left of real client",
			peer:    proxyPeer,
			proxies: trusted,
			xff:     []string{"not-an-ip, 203.0.113.50, 10.1.2.3"},
			want:    netip.MustParseAddrPort("203.0.113.50:0"),
		},
		{
			name:    "XFF multiple header lines walked right-to-left",
			peer:    proxyPeer,
			proxies: trusted,
			xff:     []string{"1.1.1.1, 203.0.113.55", "10.0.0.2, fc00::1"},
			want:    netip.MustParseAddrPort("203.0.113.55:0"),
		},
		{
			name:    "XFF all hops trusted returns leftmost trusted",
			peer:    proxyPeer,
			proxies: trusted,
			xff:     []string{"10.0.0.5, 10.0.0.6"},
			want:    netip.MustParseAddrPort("10.0.0.5:0"),
		},
		{
			name:    "XFF malformed rightmost entry fails closed to peer",
			peer:    proxyPeer,
			proxies: trusted,
			xff:     []string{"203.0.113.50, garbage"},
			want:    proxyPeer,
		},
		{
			name:    "XFF empty trailing entry fails closed to peer",
			peer:    proxyPeer,
			proxies: trusted,
			xff:     []string{"203.0.113.50, "},
			want:    proxyPeer,
		},
		{
			name:    "XFF zoned IPv6 fails closed to peer",
			peer:    proxyPeer,
			proxies: trusted,
			xff:     []string{"fe80::5%eth0"},
			want:    proxyPeer,
		},
		{
			name:      "Forwarded basic IPv4",
			peer:      proxyPeer,
			proxies:   trusted,
			forwarded: []string{"for=203.0.113.60"},
			want:      netip.MustParseAddrPort("203.0.113.60:0"),
		},
		{
			name:      "Forwarded quoted IPv4 with port and other params",
			peer:      proxyPeer,
			proxies:   trusted,
			forwarded: []string{`by=10.0.0.1;For="203.0.113.60:47011";host=game.example.com;proto=https`},
			want:      netip.MustParseAddrPort("203.0.113.60:47011"),
		},
		{
			name:      "Forwarded bracketed IPv6 without port",
			peer:      proxyPeer,
			proxies:   trusted,
			forwarded: []string{`for="[2001:db8:cafe::17]";proto=https`},
			want:      netip.MustParseAddrPort("[2001:db8:cafe::17]:0"),
		},
		{
			name:      "Forwarded bracketed IPv6 with port",
			peer:      proxyPeer,
			proxies:   trusted,
			forwarded: []string{`FOR="[2001:db8:cafe::17]:4711"`},
			want:      netip.MustParseAddrPort("[2001:db8:cafe::17]:4711"),
		},
		{
			name:      "Forwarded quoted delimiters and escapes inside other param",
			peer:      proxyPeer,
			proxies:   trusted,
			forwarded: []string{`host="a,b;for=1.2.3.4\"x";for=203.0.113.70`},
			want:      netip.MustParseAddrPort("203.0.113.70:0"),
		},
		{
			name:      "Forwarded multi-hop right-to-left ignores spoofed left",
			peer:      proxyPeer,
			proxies:   trusted,
			forwarded: []string{`for=1.2.3.4, for="203.0.113.71:9000";proto=https, for=10.0.0.9`},
			want:      netip.MustParseAddrPort("203.0.113.71:9000"),
		},
		{
			name:      "Forwarded multiple header lines right-to-left",
			peer:      proxyPeer,
			proxies:   trusted,
			forwarded: []string{`for=1.1.1.1, for=203.0.113.72`, `for="[fc00::2]:443"`},
			want:      netip.MustParseAddrPort("203.0.113.72:0"),
		},
		{
			name:      "Forwarded all hops trusted returns leftmost trusted",
			peer:      proxyPeer,
			proxies:   trusted,
			forwarded: []string{`for=10.0.0.7, for=10.0.0.8`},
			want:      netip.MustParseAddrPort("10.0.0.7:0"),
		},
		{
			name:      "Forwarded takes precedence over XFF",
			peer:      proxyPeer,
			proxies:   trusted,
			forwarded: []string{`for=203.0.113.80`},
			xff:       []string{`198.51.100.80`},
			want:      netip.MustParseAddrPort("203.0.113.80:0"),
		},
		{
			name:      "malformed Forwarded fails closed without falling back to XFF",
			peer:      proxyPeer,
			proxies:   trusted,
			forwarded: []string{`for=unknown`},
			xff:       []string{`198.51.100.80`},
			want:      proxyPeer,
		},
		{
			name:      "Forwarded obfuscated node fails closed",
			peer:      proxyPeer,
			proxies:   trusted,
			forwarded: []string{`for=_hidden`},
			want:      proxyPeer,
		},
		{
			name:      "Forwarded missing for param fails closed",
			peer:      proxyPeer,
			proxies:   trusted,
			forwarded: []string{`proto=https;host=game.example.com`},
			want:      proxyPeer,
		},
		{
			name:      "Forwarded duplicate for param fails closed",
			peer:      proxyPeer,
			proxies:   trusted,
			forwarded: []string{`for=1.2.3.4;for=203.0.113.81`},
			want:      proxyPeer,
		},
		{
			name:      "Forwarded unclosed quote fails closed",
			peer:      proxyPeer,
			proxies:   trusted,
			forwarded: []string{`for="203.0.113.81`},
			want:      proxyPeer,
		},
		{
			name:      "Forwarded trailing junk after quote fails closed",
			peer:      proxyPeer,
			proxies:   trusted,
			forwarded: []string{`for="203.0.113.81"junk`},
			want:      proxyPeer,
		},
		{
			name:      "Forwarded bracketed IPv4 rejected",
			peer:      proxyPeer,
			proxies:   trusted,
			forwarded: []string{`for="[203.0.113.81]"`},
			want:      proxyPeer,
		},
		{
			name:      "Forwarded trailing empty element fails closed",
			peer:      proxyPeer,
			proxies:   trusted,
			forwarded: []string{`for=203.0.113.81, `},
			want:      proxyPeer,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveForwardedAddr(tc.peer, tc.proxies, tc.forwarded, tc.xff)
			if got != tc.want {
				t.Fatalf("resolveForwardedAddr = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSessionTableVerifyPassesRemoteAddr(t *testing.T) {
	want := netip.MustParseAddrPort("203.0.113.99:54321")
	var got Hello
	tbl := newSessionTable(Auth{
		VerifyHello: func(h Hello) error {
			got = h
			return nil
		},
	}, 1, false)
	_, _, _, _, ok := tbl.verify(7, hello{token: []byte("tok"), clientVersion: "2.0.0"}, want)
	if !ok {
		t.Fatal("verify failed")
	}
	if got.Peer != 7 || string(got.Token) != "tok" || got.ClientVersion != "2.0.0" || got.RemoteAddr != want {
		t.Fatalf("VerifyHello received %+v, want RemoteAddr=%v", got, want)
	}
}
