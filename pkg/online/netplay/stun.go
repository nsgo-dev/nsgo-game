package netplay

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"time"
	"unicode/utf8"
)

// STUNConfig configures RFC 5389 STUN reflexive-address discovery over a bound UDP socket.
type STUNConfig struct {
	// Servers lists STUN server endpoints as "host:port" or "stun:host:port" (default port 3478 when omitted).
	Servers []string
	// Timeout bounds the entire discovery operation across all configured servers; zero uses 3 seconds.
	Timeout time.Duration
	// RetransmitInterval is the initial RFC 5389 §7.2.1 retransmission timeout before exponential backoff; zero uses 250ms.
	RetransmitInterval time.Duration
	// MaxAttempts caps Binding Request transmissions per server; zero uses 5.
	MaxAttempts int
}

const (
	// STUNMagicCookie is the fixed 32-bit RFC 5389 magic cookie value placed at header bytes 4..7.
	STUNMagicCookie uint32 = 0x2112A442

	stunHeaderSize = 20

	stunTypeBindingRequest       uint16 = 0x0001
	stunTypeBindingResponse      uint16 = 0x0101
	stunTypeBindingErrorResponse uint16 = 0x0111

	stunAttrMappedAddress    uint16 = 0x0001
	stunAttrErrorCode        uint16 = 0x0009
	stunAttrXORMappedAddress uint16 = 0x0020

	stunFamilyIPv4 byte = 0x01
	stunFamilyIPv6 byte = 0x02

	stunMaxPacketSize = 1500
)

var (
	// ErrInvalidSTUNPacket reports a truncated, malformed, or non-RFC-5389 STUN packet.
	ErrInvalidSTUNPacket = errors.New("net: invalid STUN packet")
	// ErrSTUNTransactionMismatch reports a STUN response whose 96-bit transaction ID does not match the request.
	ErrSTUNTransactionMismatch = errors.New("net: STUN transaction ID mismatch")
	// ErrSTUNTimeout reports that no matching STUN response arrived before the deadline or retry limit.
	ErrSTUNTimeout = errors.New("net: STUN request timed out")
)

// STUNTransactionID is a 96-bit RFC 5389 STUN transaction identifier.
type STUNTransactionID [12]byte

// NewSTUNTransactionID generates a cryptographically random 96-bit STUN transaction ID.
func NewSTUNTransactionID() STUNTransactionID {
	var id STUNTransactionID
	_, _ = rand.Read(id[:])
	return id
}

// STUNError represents an RFC 5389 Binding Error Response carrying an ERROR-CODE attribute.
type STUNError struct {
	Code   int
	Reason string
}

// Error formats the STUN error code and reason phrase.
func (e *STUNError) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("net: STUN error %d: %s", e.Code, e.Reason)
	}
	return fmt.Sprintf("net: STUN error %d", e.Code)
}

// IsSTUNPacket reports whether pkt begins with an RFC 5389 STUN header (top two bits zero and magic cookie 0x2112A442).
// Per RFC 5764 / RFC 7983, this cleanly demultiplexes STUN traffic from game transport and hole-punching packets on the same UDP socket.
func IsSTUNPacket(pkt []byte) bool {
	if len(pkt) < stunHeaderSize {
		return false
	}
	if pkt[0]&0xC0 != 0 {
		return false
	}
	return binary.BigEndian.Uint32(pkt[4:8]) == STUNMagicCookie
}

// EncodeSTUNBindingRequest encodes an RFC 5389 Binding Request (20 bytes) with txID.
func EncodeSTUNBindingRequest(txID STUNTransactionID) []byte {
	b := make([]byte, stunHeaderSize)
	binary.BigEndian.PutUint16(b[0:2], stunTypeBindingRequest)
	binary.BigEndian.PutUint16(b[2:4], 0)
	binary.BigEndian.PutUint32(b[4:8], STUNMagicCookie)
	copy(b[8:20], txID[:])
	return b
}

// DecodeSTUNBindingRequest validates an RFC 5389 Binding Request and returns its 96-bit transaction ID.
func DecodeSTUNBindingRequest(pkt []byte) (STUNTransactionID, error) {
	msgType, txID, attrs, err := parseSTUNHeader(pkt)
	if err != nil {
		return STUNTransactionID{}, err
	}
	if msgType != stunTypeBindingRequest {
		return STUNTransactionID{}, fmt.Errorf("%w: unexpected message type 0x%04x", ErrInvalidSTUNPacket, msgType)
	}
	if err := validateSTUNAttributes(attrs); err != nil {
		return STUNTransactionID{}, err
	}
	return txID, nil
}

// EncodeSTUNBindingResponse encodes an RFC 5389 Binding Success Response containing an XOR-MAPPED-ADDRESS attribute for addr (IPv4 or IPv6).
func EncodeSTUNBindingResponse(txID STUNTransactionID, addr netip.AddrPort) ([]byte, error) {
	return encodeSTUNAddressResponse(txID, addr, true)
}

// EncodeSTUNMappedResponse encodes an RFC 5389 Binding Success Response containing a legacy MAPPED-ADDRESS attribute for addr (IPv4 or IPv6).
func EncodeSTUNMappedResponse(txID STUNTransactionID, addr netip.AddrPort) ([]byte, error) {
	return encodeSTUNAddressResponse(txID, addr, false)
}

func encodeSTUNAddressResponse(txID STUNTransactionID, addr netip.AddrPort, xor bool) ([]byte, error) {
	if !addr.IsValid() {
		return nil, fmt.Errorf("%w: invalid address", ErrInvalidSTUNPacket)
	}
	ip := addr.Addr().WithZone("").Unmap()
	port := addr.Port()

	var attrType uint16 = stunAttrMappedAddress
	if xor {
		attrType = stunAttrXORMappedAddress
	}

	var attrLen int
	var family byte
	if ip.Is4() {
		family = stunFamilyIPv4
		attrLen = 8
	} else if ip.Is6() {
		family = stunFamilyIPv6
		attrLen = 20
	} else {
		return nil, fmt.Errorf("%w: unsupported address family", ErrInvalidSTUNPacket)
	}

	msgLen := 4 + attrLen // TLV header (4) + value (already multiple of 4)
	b := make([]byte, stunHeaderSize+msgLen)
	binary.BigEndian.PutUint16(b[0:2], stunTypeBindingResponse)
	binary.BigEndian.PutUint16(b[2:4], uint16(msgLen))
	binary.BigEndian.PutUint32(b[4:8], STUNMagicCookie)
	copy(b[8:20], txID[:])

	binary.BigEndian.PutUint16(b[20:22], attrType)
	binary.BigEndian.PutUint16(b[22:24], uint16(attrLen))
	b[24] = 0
	b[25] = family

	wirePort := port
	if xor {
		wirePort ^= uint16(STUNMagicCookie >> 16)
	}
	binary.BigEndian.PutUint16(b[26:28], wirePort)

	if ip.Is4() {
		a4 := ip.As4()
		if xor {
			var cookie [4]byte
			binary.BigEndian.PutUint32(cookie[:], STUNMagicCookie)
			for i := range 4 {
				b[28+i] = a4[i] ^ cookie[i]
			}
		} else {
			copy(b[28:32], a4[:])
		}
	} else {
		a16 := ip.As16()
		if xor {
			var mask [16]byte
			binary.BigEndian.PutUint32(mask[0:4], STUNMagicCookie)
			copy(mask[4:16], txID[:])
			for i := range 16 {
				b[28+i] = a16[i] ^ mask[i]
			}
		} else {
			copy(b[28:44], a16[:])
		}
	}
	return b, nil
}

// EncodeSTUNErrorResponse encodes an RFC 5389 Binding Error Response with an ERROR-CODE attribute.
func EncodeSTUNErrorResponse(txID STUNTransactionID, code int, reason string) []byte {
	if code < 300 || code > 699 {
		code = 500
	}
	class := byte(code / 100)
	number := byte(code % 100)
	reasonBytes := []byte(truncateReason(reason, 763))
	attrLen := 4 + len(reasonBytes)
	paddedLen := (attrLen + 3) &^ 3
	msgLen := 4 + paddedLen

	b := make([]byte, stunHeaderSize+msgLen)
	binary.BigEndian.PutUint16(b[0:2], stunTypeBindingErrorResponse)
	binary.BigEndian.PutUint16(b[2:4], uint16(msgLen))
	binary.BigEndian.PutUint32(b[4:8], STUNMagicCookie)
	copy(b[8:20], txID[:])

	binary.BigEndian.PutUint16(b[20:22], stunAttrErrorCode)
	binary.BigEndian.PutUint16(b[22:24], uint16(attrLen))
	b[24] = 0
	b[25] = 0
	b[26] = class & 0x07
	b[27] = number
	copy(b[28:28+len(reasonBytes)], reasonBytes)
	return b
}

// DecodeSTUNBindingResponse validates an RFC 5389 Binding Response against expectedTxID and extracts the reflexive address, preferring XOR-MAPPED-ADDRESS over MAPPED-ADDRESS.
// On a Binding Error Response matching expectedTxID, it returns a *STUNError.
func DecodeSTUNBindingResponse(pkt []byte, expectedTxID STUNTransactionID) (netip.AddrPort, error) {
	msgType, txID, attrs, err := parseSTUNHeader(pkt)
	if err != nil {
		return netip.AddrPort{}, err
	}
	if txID != expectedTxID {
		return netip.AddrPort{}, ErrSTUNTransactionMismatch
	}
	switch msgType {
	case stunTypeBindingResponse:
		var xorAddr netip.AddrPort
		var hasXOR bool
		var mappedAddr netip.AddrPort
		var hasMapped bool
		if err := walkSTUNAttributes(attrs, func(attrType uint16, val []byte) error {
			switch attrType {
			case stunAttrXORMappedAddress:
				ap, err := decodeSTUNAddress(val, txID, true)
				if err != nil {
					return err
				}
				xorAddr = ap
				hasXOR = true
			case stunAttrMappedAddress:
				ap, err := decodeSTUNAddress(val, txID, false)
				if err != nil {
					return err
				}
				mappedAddr = ap
				hasMapped = true
			}
			return nil
		}); err != nil {
			return netip.AddrPort{}, err
		}
		if hasXOR {
			return xorAddr, nil
		}
		if hasMapped {
			return mappedAddr, nil
		}
		return netip.AddrPort{}, fmt.Errorf("%w: response missing XOR-MAPPED-ADDRESS and MAPPED-ADDRESS", ErrInvalidSTUNPacket)

	case stunTypeBindingErrorResponse:
		var stunErr *STUNError
		if err := walkSTUNAttributes(attrs, func(attrType uint16, val []byte) error {
			if attrType == stunAttrErrorCode {
				se, err := decodeSTUNErrorCode(val)
				if err != nil {
					return err
				}
				stunErr = se
			}
			return nil
		}); err != nil {
			return netip.AddrPort{}, err
		}
		if stunErr != nil {
			return netip.AddrPort{}, stunErr
		}
		return netip.AddrPort{}, &STUNError{Code: 500, Reason: "binding error response"}

	default:
		return netip.AddrPort{}, fmt.Errorf("%w: unexpected message type 0x%04x", ErrInvalidSTUNPacket, msgType)
	}
}

func parseSTUNHeader(pkt []byte) (msgType uint16, txID STUNTransactionID, attrs []byte, err error) {
	if len(pkt) < stunHeaderSize || len(pkt) > stunMaxPacketSize {
		return 0, STUNTransactionID{}, nil, fmt.Errorf("%w: length %d", ErrInvalidSTUNPacket, len(pkt))
	}
	if pkt[0]&0xC0 != 0 {
		return 0, STUNTransactionID{}, nil, fmt.Errorf("%w: top two bits must be zero", ErrInvalidSTUNPacket)
	}
	if binary.BigEndian.Uint32(pkt[4:8]) != STUNMagicCookie {
		return 0, STUNTransactionID{}, nil, fmt.Errorf("%w: bad magic cookie", ErrInvalidSTUNPacket)
	}
	msgType = binary.BigEndian.Uint16(pkt[0:2])
	msgLen := int(binary.BigEndian.Uint16(pkt[2:4]))
	if msgLen%4 != 0 || stunHeaderSize+msgLen != len(pkt) {
		return 0, STUNTransactionID{}, nil, fmt.Errorf("%w: declared length %d does not match packet size %d", ErrInvalidSTUNPacket, msgLen, len(pkt))
	}
	copy(txID[:], pkt[8:20])
	return msgType, txID, pkt[stunHeaderSize:], nil
}

func validateSTUNAttributes(attrs []byte) error {
	return walkSTUNAttributes(attrs, func(uint16, []byte) error { return nil })
}

func walkSTUNAttributes(attrs []byte, fn func(attrType uint16, val []byte) error) error {
	off := 0
	for off < len(attrs) {
		if len(attrs)-off < 4 {
			return fmt.Errorf("%w: truncated attribute header", ErrInvalidSTUNPacket)
		}
		attrType := binary.BigEndian.Uint16(attrs[off : off+2])
		attrLen := int(binary.BigEndian.Uint16(attrs[off+2 : off+4]))
		off += 4
		if attrLen > len(attrs)-off {
			return fmt.Errorf("%w: attribute 0x%04x length %d exceeds remaining %d", ErrInvalidSTUNPacket, attrType, attrLen, len(attrs)-off)
		}
		val := attrs[off : off+attrLen]
		padded := (attrLen + 3) &^ 3
		if padded > len(attrs)-off {
			return fmt.Errorf("%w: attribute 0x%04x padding exceeds message boundary", ErrInvalidSTUNPacket, attrType)
		}
		off += padded
		if err := fn(attrType, val); err != nil {
			return err
		}
	}
	return nil
}

func decodeSTUNAddress(val []byte, txID STUNTransactionID, xor bool) (netip.AddrPort, error) {
	if len(val) < 4 {
		return netip.AddrPort{}, fmt.Errorf("%w: short address attribute (%d bytes)", ErrInvalidSTUNPacket, len(val))
	}
	family := val[1]
	port := binary.BigEndian.Uint16(val[2:4])
	if xor {
		port ^= uint16(STUNMagicCookie >> 16)
	}
	switch family {
	case stunFamilyIPv4:
		if len(val) != 8 {
			return netip.AddrPort{}, fmt.Errorf("%w: invalid IPv4 address attribute length %d", ErrInvalidSTUNPacket, len(val))
		}
		var a4 [4]byte
		copy(a4[:], val[4:8])
		if xor {
			var cookie [4]byte
			binary.BigEndian.PutUint32(cookie[:], STUNMagicCookie)
			for i := range 4 {
				a4[i] ^= cookie[i]
			}
		}
		return netip.AddrPortFrom(netip.AddrFrom4(a4), port), nil

	case stunFamilyIPv6:
		if len(val) != 20 {
			return netip.AddrPort{}, fmt.Errorf("%w: invalid IPv6 address attribute length %d", ErrInvalidSTUNPacket, len(val))
		}
		var a16 [16]byte
		copy(a16[:], val[4:20])
		if xor {
			var mask [16]byte
			binary.BigEndian.PutUint32(mask[0:4], STUNMagicCookie)
			copy(mask[4:16], txID[:])
			for i := range 16 {
				a16[i] ^= mask[i]
			}
		}
		return netip.AddrPortFrom(netip.AddrFrom16(a16).Unmap(), port), nil

	default:
		return netip.AddrPort{}, fmt.Errorf("%w: unknown STUN address family 0x%02x", ErrInvalidSTUNPacket, family)
	}
}

func decodeSTUNErrorCode(val []byte) (*STUNError, error) {
	if len(val) < 4 {
		return nil, fmt.Errorf("%w: short ERROR-CODE attribute", ErrInvalidSTUNPacket)
	}
	class := int(val[2] & 0x07)
	number := int(val[3])
	if class < 3 || class > 6 || number >= 100 {
		return nil, fmt.Errorf("%w: invalid ERROR-CODE %d/%d", ErrInvalidSTUNPacket, class, number)
	}
	reasonBytes := val[4:]
	reason := ""
	if utf8.Valid(reasonBytes) {
		reason = string(reasonBytes)
	}
	return &STUNError{
		Code:   class*100 + number,
		Reason: reason,
	}, nil
}
