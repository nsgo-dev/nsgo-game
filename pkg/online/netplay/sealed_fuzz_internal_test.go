package netplay

import (
	"bytes"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
)

func FuzzParseSealed(f *testing.F) {
	var key [hsKeySize]byte
	for i := range key {
		key[i] = byte(i + 1)
	}
	c := newUDPCipher(key)
	f.Add(c.seal(nil, udpDirClientToServer, udpData, 2, 1, ChannelUnreliable, []byte("hello")))
	f.Add(c.seal(nil, udpDirServerToClient, udpPong, 1, 7, ChannelReliableOrdered, nil))
	f.Add(make([]byte, udpSealedHeader))
	f.Add(make([]byte, udpSealedHeader-1))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		var (
			sh sealedHeader
			ok bool
		)
		fuzztest.CheckAlloc(t, "parseSealed", len(data), 16, 1<<20, func() {
			sh, ok = parseSealed(data)
		})
		if len(data) < udpSealedHeader {
			if ok {
				t.Fatalf("parseSealed accepted %d-byte datagram (< %d)", len(data), udpSealedHeader)
			}
			return
		}
		if !ok {
			t.Fatalf("parseSealed rejected %d-byte datagram (>= %d)", len(data), udpSealedHeader)
		}
		if sh.typ != data[0] || Channel(data[9]&^wireFlagCompressed) != sh.ch || ((data[9]&wireFlagCompressed) != 0) != sh.compressed {
			t.Fatalf("parseSealed header fields do not match raw bytes")
		}
		// Exercise authenticated open path as well; arbitrary bytes must never panic or over-allocate.
		fuzztest.CheckAlloc(t, "udpCipher.open", len(data), 16, 1<<20, func() {
			_, _ = c.open(nil, udpDirClientToServer, data)
		})
	})
}

func FuzzUDPReliableAndFragmentDatagrams(f *testing.F) {
	f.Add(uint8(udpReliable), uint8(ChannelReliableOrdered), encodeUDPReliablePayload(1, 0, 1, []byte("hello")))
	f.Add(uint8(udpServerReliable), uint8(ReliableLane(0)), encodeUDPReliablePayload(2, 0, 2, []byte("part0")))
	f.Add(uint8(udpAck), uint8(ChannelReliableOrdered), encodeUDPAckPayload(1, 0x05))
	f.Add(uint8(udpFragment), uint8(ChannelUnreliable), encodeUDPFragmentPayload(7, 0, 3, []byte("frag0")))
	f.Add(uint8(udpServerFragment), uint8(ChannelUnreliableSequenced), encodeUDPFragmentPayload(9, 1, 2, []byte("frag1")))
	f.Add(uint8(udpPacked), uint8(ChannelReliableOrdered), encodeUDPPackedPayload(nil, []udpPackedAck{{ch: ChannelReliableOrdered, next: 2, mask: 0x05}}, []udpPackedItem{{typ: udpReliable, rawCh: byte(ChannelReliableOrdered), body: encodeUDPReliablePayload(1, 0, 1, []byte("packed"))}}))
	f.Add(uint8(udpData), uint8(ChannelUnreliableSequenced), []byte("seq-data"))
	f.Add(uint8(udpReliable), uint8(ChannelReliableOrdered), []byte{})
	f.Add(uint8(udpAck), uint8(ChannelReliableOrdered), make([]byte, udpAckPayloadSize-1))
	f.Add(uint8(udpFragment), uint8(ChannelUnreliable), []byte{0, 0, 0, 1, 0, 5, 0, 2})

	f.Fuzz(func(t *testing.T, typ, rawCh uint8, payload []byte) {
		fuzztest.CheckAlloc(t, "decodeUDPReliablePayload", len(payload), 16, 1<<20, func() {
			if relSeq, fi, fc, data, ok := decodeUDPReliablePayload(payload); ok {
				rt := encodeUDPReliablePayload(relSeq, fi, fc, data)
				if !bytes.Equal(rt, payload) {
					t.Fatalf("UDPReliablePayload round-trip mismatch")
				}
			}
		})
		fuzztest.CheckAlloc(t, "decodeUDPAckPayload", len(payload), 16, 1<<20, func() {
			if next, mask, ok := decodeUDPAckPayload(payload); ok {
				rt := encodeUDPAckPayload(next, mask)
				if !bytes.Equal(rt, payload) {
					t.Fatalf("UDPAckPayload round-trip mismatch")
				}
			}
		})
		fuzztest.CheckAlloc(t, "decodeUDPFragmentPayload", len(payload), 16, 1<<20, func() {
			if msgID, fi, fc, data, ok := decodeUDPFragmentPayload(payload); ok {
				rt := encodeUDPFragmentPayload(msgID, fi, fc, data)
				if !bytes.Equal(rt, payload) {
					t.Fatalf("UDPFragmentPayload round-trip mismatch")
				}
			}
		})

		const maxReasm = 4096
		cfg := ChannelConfig{Lanes: 4, MTU: 512, MaxReassemblyBytes: maxReasm}
		var st udpPeerState
		cipher := newUDPCipher([32]byte{1, 2, 3, 4})
		var sendSeq uint32
		now := time.Unix(1_700_000_000, 0)
		ch := Channel(rawCh &^ wireFlagCompressed)
		compressed := (rawCh & wireFlagCompressed) != 0

		fuzztest.CheckAlloc(t, "udpPeerState.handle", len(payload), 64, 1<<20, func() {
			switch typ {
			case udpData, udpServerData:
				st.handleDataCompressed(ch, 1, payload, compressed, 2, cfg, maxReasm, nil, func(Packet) {})
			case udpFragment, udpServerFragment:
				st.handleFragmentCompressed(ch, payload, compressed, 2, cfg, now, maxReasm, nil, func(Packet) {})
			case udpReliable, udpServerReliable:
				_ = st.handleReliableCompressed(ch, payload, compressed, 2, cfg, udpDirServerToClient, 2, udpServerAck, &sendSeq, &cipher, maxReasm, nil, nil, func(Packet) bool { return true })
			case udpAck, udpServerAck:
				st.handleAck(ch, 1, payload, cfg, now)
			case udpPacked:
				st.handlePacked(1, payload, 2, cfg, now, maxReasm, udpData, udpReliable, udpFragment, nil, nil, func(Packet) bool { return true })
			case udpServerPacked:
				st.handlePacked(1, payload, 2, cfg, now, maxReasm, udpServerData, udpServerReliable, udpServerFragment, nil, nil, func(Packet) bool { return true })
			}
		})
		if held := st.partialBytes(); held > maxReasm {
			t.Fatalf("udpPeerState held %d partial bytes (> cap %d)", held, maxReasm)
		}
	})
}

func FuzzDecodePackedHeaders(f *testing.F) {
	f.Add(encodeUDPPackedPayload(nil, []udpPackedAck{{ch: ChannelReliableOrdered, next: 12, mask: 0x15}}, []udpPackedItem{{typ: udpReliable, rawCh: byte(ChannelReliableOrdered), body: []byte("abc")}}))
	f.Add(encodeRelayPacked([]AckHeader{{Next: 9, Mask: 0x03}}, []relayPackedItem{{kind: relayBodyReliable, seq: 9, payload: []byte("xyz")}}))
	f.Add([]byte{1, 0})
	f.Add([]byte{relayBodyPacked, 1, 0})
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzztest.CheckAlloc(t, "decodeUDPPackedPayload", len(data), 16, 1<<20, func() {
			if acks, items, ok := decodeUDPPackedPayload(data); ok {
				rt := encodeUDPPackedPayload(nil, acks, items)
				if !bytes.Equal(rt, data) {
					t.Fatalf("UDPPackedPayload round-trip mismatch")
				}
			}
		})
		fuzztest.CheckAlloc(t, "decodeRelayPacked", len(data), 16, 1<<20, func() {
			if acks, items, ok := decodeRelayPacked(data); ok {
				rt := encodeRelayPacked(acks, items)
				if !bytes.Equal(rt, data) {
					t.Fatalf("RelayPacked round-trip mismatch")
				}
			}
		})
	})
}
