package netplay_test

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

func TestSTUNBindingRequestEncodeDecode(t *testing.T) {
	txID := netplay.STUNTransactionID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	req := netplay.EncodeSTUNBindingRequest(txID)
	if len(req) != 20 {
		t.Fatalf("request length = %d, want 20", len(req))
	}
	if !netplay.IsSTUNPacket(req) {
		t.Fatal("IsSTUNPacket = false for valid Binding Request")
	}
	if got := binary.BigEndian.Uint32(req[4:8]); got != netplay.STUNMagicCookie {
		t.Fatalf("magic cookie = 0x%08x, want 0x%08x", got, netplay.STUNMagicCookie)
	}
	gotTxID, err := netplay.DecodeSTUNBindingRequest(req)
	if err != nil {
		t.Fatalf("DecodeSTUNBindingRequest: %v", err)
	}
	if gotTxID != txID {
		t.Fatalf("txID = %x, want %x", gotTxID, txID)
	}
}

func TestSTUNXORMappedAddressIPv4AndIPv6(t *testing.T) {
	txID := netplay.STUNTransactionID{
		0xb7, 0xe7, 0xa7, 0x01, 0xbc, 0x34, 0xd6, 0x86, 0xfa, 0x87, 0xdf, 0xae,
	}

	cases := []struct {
		name string
		addr netip.AddrPort
	}{
		{"ipv4_rfc5769", netip.MustParseAddrPort("192.0.2.1:32853")},
		{"ipv4_high_port", netip.MustParseAddrPort("203.0.113.42:54321")},
		{"ipv6_rfc5769", netip.MustParseAddrPort("[2001:db8:1234:5678:11:2233:4455:6677]:32853")},
		{"ipv6_loopback", netip.MustParseAddrPort("[::1]:45678")},
		{"ipv4_mapped_ipv6_unmaps", netip.MustParseAddrPort("[::ffff:198.51.100.7]:9001")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := netplay.EncodeSTUNBindingResponse(txID, tc.addr)
			if err != nil {
				t.Fatalf("EncodeSTUNBindingResponse: %v", err)
			}
			if !netplay.IsSTUNPacket(resp) {
				t.Fatal("IsSTUNPacket = false for valid Binding Response")
			}
			got, err := netplay.DecodeSTUNBindingResponse(resp, txID)
			if err != nil {
				t.Fatalf("DecodeSTUNBindingResponse: %v", err)
			}
			want := netip.AddrPortFrom(tc.addr.Addr().Unmap(), tc.addr.Port())
			if got != want {
				t.Fatalf("decoded addr = %s, want %s", got, want)
			}

			// Verify XOR masking for IPv4 RFC 5769 §2.2 vector explicitly.
			if tc.name == "ipv4_rfc5769" {
				// 32853 (0x8055) ^ 0x2112 = 0xa147
				if gotPort := binary.BigEndian.Uint16(resp[26:28]); gotPort != 0xa147 {
					t.Fatalf("x-port = 0x%04x, want 0xa147", gotPort)
				}
				// 192.0.2.1 (0xc0000201) ^ 0x2112a442 = 0xe112a643
				if gotIP := binary.BigEndian.Uint32(resp[28:32]); gotIP != 0xe112a643 {
					t.Fatalf("x-ip = 0x%08x, want 0xe112a643", gotIP)
				}
			}
		})
	}
}

func TestSTUNRFC5769CanonicalVectorIPv6(t *testing.T) {
	// RFC 5769 §2.3 IPv6 Binding Response with XOR-MAPPED-ADDRESS [2001:db8:1234:5678:11:2233:4455:6677]:32853
	// plus SOFTWARE attribute with non-4-byte-aligned length (padded to 4 bytes).
	rawHex := "" +
		"01010038" + // Binding Success Response, length 56 (32-byte SOFTWARE + 24-byte XOR-MAPPED-ADDRESS)
		"2112a442" + // Magic cookie
		"b7e7a701bc34d686fa87dfae" + // Transaction ID
		"8022001b" + // SOFTWARE (0x8022), length 27 (padded to 28)
		"7465737420766563746f7220776974682070616464696e67206f6b00" + // 27 bytes + 1 pad byte
		"00200014" + // XOR-MAPPED-ADDRESS (0x0020), length 20
		"0002a147" + // reserved, IPv6, x-port (32853 ^ 0x2112)
		"0113a9fa" + // 2001:0db8 ^ 2112:a442
		"a5d3f179" + // 1234:5678 ^ b7e7:a701
		"bc25f4b5" + // 0011:2233 ^ bc34:d686
		"bed2b9d9" // 4455:6677 ^ fa87:dfae

	pkt, err := hex.DecodeString(rawHex)
	if err != nil {
		t.Fatalf("hex decode: %v", err)
	}
	txID := netplay.STUNTransactionID{
		0xb7, 0xe7, 0xa7, 0x01, 0xbc, 0x34, 0xd6, 0x86, 0xfa, 0x87, 0xdf, 0xae,
	}
	got, err := netplay.DecodeSTUNBindingResponse(pkt, txID)
	if err != nil {
		t.Fatalf("DecodeSTUNBindingResponse: %v", err)
	}
	want := netip.MustParseAddrPort("[2001:db8:1234:5678:11:2233:4455:6677]:32853")
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestSTUNMappedAddressFallbackAndPreference(t *testing.T) {
	txID := netplay.NewSTUNTransactionID()
	for _, want := range []netip.AddrPort{
		netip.MustParseAddrPort("198.51.100.9:12345"),
		netip.MustParseAddrPort("[2001:db8::42]:54321"),
	} {
		resp, err := netplay.EncodeSTUNMappedResponse(txID, want)
		if err != nil {
			t.Fatalf("EncodeSTUNMappedResponse(%s): %v", want, err)
		}
		got, err := netplay.DecodeSTUNBindingResponse(resp, txID)
		if err != nil {
			t.Fatalf("DecodeSTUNBindingResponse(%s): %v", want, err)
		}
		if got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}

	// Build a packet carrying both MAPPED-ADDRESS and XOR-MAPPED-ADDRESS, plus unaligned padded unknown attributes; XOR-MAPPED-ADDRESS must win.
	mappedResp, _ := netplay.EncodeSTUNMappedResponse(txID, netip.MustParseAddrPort("192.0.2.10:1111"))
	xorResp, _ := netplay.EncodeSTUNBindingResponse(txID, netip.MustParseAddrPort("192.0.2.20:2222"))

	// Unknown attribute 0x8028 with length 1 (padded to 4) + length 3 (padded to 4).
	unknown1 := []byte{0x80, 0x28, 0x00, 0x01, 'A', 0, 0, 0}
	unknown3 := []byte{0x80, 0x29, 0x00, 0x03, 'X', 'Y', 'Z', 0}
	attrs := append([]byte{}, unknown1...)
	attrs = append(attrs, mappedResp[20:]...)
	attrs = append(attrs, unknown3...)
	attrs = append(attrs, xorResp[20:]...)

	combined := make([]byte, 20+len(attrs))
	copy(combined[:20], xorResp[:20])
	binary.BigEndian.PutUint16(combined[2:4], uint16(len(attrs)))
	copy(combined[20:], attrs)

	got, err := netplay.DecodeSTUNBindingResponse(combined, txID)
	if err != nil {
		t.Fatalf("DecodeSTUNBindingResponse(combined): %v", err)
	}
	want := netip.MustParseAddrPort("192.0.2.20:2222")
	if got != want {
		t.Fatalf("got %s, want %s (XOR-MAPPED-ADDRESS must take precedence)", got, want)
	}
}

func TestSTUNErrorResponseAndMalformedPackets(t *testing.T) {
	txID := netplay.NewSTUNTransactionID()
	otherTxID := netplay.NewSTUNTransactionID()
	if otherTxID == txID {
		otherTxID[0] ^= 0xFF
	}

	errPkt := netplay.EncodeSTUNErrorResponse(txID, 420, "Unknown Attribute")
	_, err := netplay.DecodeSTUNBindingResponse(errPkt, txID)
	var stunErr *netplay.STUNError
	if !errors.As(err, &stunErr) || stunErr.Code != 420 || stunErr.Reason != "Unknown Attribute" {
		t.Fatalf("err = %v, want *STUNError{420, Unknown Attribute}", err)
	}

	// Oversized multibyte UTF-8 reason must be truncated cleanly on a rune boundary.
	longUTF8 := strings.Repeat("错误", 300) // 1800 bytes of 3-byte runes
	utf8ErrPkt := netplay.EncodeSTUNErrorResponse(txID, 500, longUTF8)
	_, err = netplay.DecodeSTUNBindingResponse(utf8ErrPkt, txID)
	var utf8StunErr *netplay.STUNError
	if !errors.As(err, &utf8StunErr) || utf8StunErr.Code != 500 || !utf8.ValidString(utf8StunErr.Reason) || len(utf8StunErr.Reason) == 0 || len(utf8StunErr.Reason) > 763 {
		t.Fatalf("utf8 STUNError = %+v (err=%v), want valid truncated UTF-8 reason", utf8StunErr, err)
	}

	valid, _ := netplay.EncodeSTUNBindingResponse(txID, netip.MustParseAddrPort("192.0.2.1:3478"))
	if _, err := netplay.DecodeSTUNBindingResponse(valid, otherTxID); !errors.Is(err, netplay.ErrSTUNTransactionMismatch) {
		t.Fatalf("mismatched txID err = %v, want ErrSTUNTransactionMismatch", err)
	}

	// Non-STUN game packets must fail IsSTUNPacket cleanly.
	for _, nonSTUN := range [][]byte{
		nil,
		{0x00, 0x01},
		{0xB1, 0, 0, 0, 0x21, 0x12, 0xa4, 0x42, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
		{0xD0, 0, 0, 0, 0x21, 0x12, 0xa4, 0x42, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0},
	} {
		if netplay.IsSTUNPacket(nonSTUN) {
			t.Fatalf("IsSTUNPacket(%x) = true, want false", nonSTUN)
		}
	}

	badCookie := append([]byte(nil), valid...)
	badCookie[4] ^= 0x01

	badTopBits := append([]byte(nil), valid...)
	badTopBits[0] |= 0x40

	badLenNotMult4 := append([]byte(nil), valid...)
	binary.BigEndian.PutUint16(badLenNotMult4[2:4], 10)

	truncated := valid[:len(valid)-2]
	trailing := append(append([]byte(nil), valid...), 0, 0, 0, 0)

	oversizedAttr := append([]byte(nil), valid...)
	binary.BigEndian.PutUint16(oversizedAttr[22:24], 999)

	badFamily := append([]byte(nil), valid...)
	badFamily[25] = 0x03

	badIPv4Len := make([]byte, 20+12)
	copy(badIPv4Len[:20], valid[:20])
	binary.BigEndian.PutUint16(badIPv4Len[2:4], 12)
	binary.BigEndian.PutUint16(badIPv4Len[20:22], 0x0020)
	binary.BigEndian.PutUint16(badIPv4Len[22:24], 7) // invalid IPv4 attr len (padded to 8)
	badIPv4Len[25] = 0x01

	emptyAttrs := make([]byte, 20)
	copy(emptyAttrs, valid[:20])
	binary.BigEndian.PutUint16(emptyAttrs[2:4], 0)

	badCases := []struct {
		name string
		pkt  []byte
	}{
		{"too_short", valid[:19]},
		{"bad_cookie", badCookie},
		{"bad_top_bits", badTopBits},
		{"len_not_mult_4", badLenNotMult4},
		{"truncated", truncated},
		{"trailing_bytes", trailing},
		{"oversized_attr", oversizedAttr},
		{"bad_family", badFamily},
		{"bad_ipv4_len", badIPv4Len},
		{"missing_address_attr", emptyAttrs},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := netplay.DecodeSTUNBindingResponse(tc.pkt, txID); !errors.Is(err, netplay.ErrInvalidSTUNPacket) {
				t.Fatalf("%s: err = %v, want ErrInvalidSTUNPacket", tc.name, err)
			}
		})
	}
}
