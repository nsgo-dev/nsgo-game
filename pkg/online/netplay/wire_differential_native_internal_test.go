//go:build !js

package netplay

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/wire"
)

func FuzzWireUDPSealedDatagram(f *testing.F) {
	f.Add(uint8(0), uint32(2), uint32(1), uint8(ChannelUnreliable), []byte("udp-data"))
	f.Add(uint8(1), uint32(1), uint32(55), uint8(ChannelUnreliableSequenced), []byte(nil))
	f.Add(uint8(2), uint32(99), uint32(12345), uint8(ChannelUnreliable), []byte{0, 255})
	f.Add(uint8(5), uint32(7), uint32(42), uint8(ChannelUnreliable), []byte("peer-data"))
	f.Add(uint8(7), uint32(3), uint32(10), uint8(ChannelReliableOrdered), []byte("rel-data"))
	f.Add(uint8(8), uint32(4), uint32(11), uint8(ReliableLane(1)), []byte("lane-data"))
	f.Add(uint8(9), uint32(5), uint32(12), uint8(ChannelReliableOrdered), []byte("ack"))
	f.Add(uint8(11), uint32(6), uint32(13), uint8(ChannelUnreliableSequenced), []byte("frag"))

	types := []byte{
		udpData, udpServerData, udpPing, udpPong, udpBye, udpPeerData, udpKick,
		udpReliable, udpServerReliable, udpAck, udpServerAck, udpFragment, udpServerFragment,
		udpServerPing, udpClientPong, udpPacked, udpServerPacked,
	}

	f.Fuzz(func(t *testing.T, typIdx uint8, peer, seq uint32, rawCh uint8, payload []byte) {
		typ := types[int(typIdx)%len(types)]
		ch := Channel(rawCh % uint8(FirstReliableLane+MaxReliableLanes))
		var key [hsKeySize]byte
		for i := range key {
			key[i] = byte(i + int(peer))
		}
		dir := udpDirClientToServer
		switch typ {
		case udpServerData, udpPong, udpKick, udpServerReliable, udpServerAck, udpServerFragment, udpServerPing, udpServerPacked:
			dir = udpDirServerToClient
		case udpPeerData:
			dir = peer + 1
		}
		c := newUDPCipher(key)
		want := c.seal(nil, dir, typ, PeerID(peer), seq, ch, payload)
		sealed := want[udpCleartextHeader:]

		got := wire.AppendUDPSealedDatagram(nil, &wire.UDPSealedDatagram{
			Type:    wire.UDPDatagramType(typ),
			Peer:    peer,
			Seq:     seq,
			Channel: uint8(ch),
			Sealed:  sealed,
		})
		if !bytes.Equal(got, want) {
			t.Fatalf("UDPSealedDatagram encode mismatch: got %x, want %x", got, want)
		}

		sh, ok := parseSealed(want)
		var dec wire.UDPSealedDatagram
		n, err := wire.DecodeUDPSealedDatagram(want, &dec)
		if !ok || err != nil || n != len(want) {
			t.Fatalf("UDPSealedDatagram decode failed: ok=%v err=%v n=%d/%d", ok, err, n, len(want))
		}
		if byte(dec.Type) != sh.typ || PeerID(dec.Peer) != sh.peer || dec.Seq != sh.seq || Channel(dec.Channel) != sh.ch || !bytes.Equal(dec.Sealed, sealed) {
			t.Fatalf("UDPSealedDatagram decode mismatch")
		}
		pt, opened := c.open(nil, dir, got)
		if !opened || !bytes.Equal(pt, payload) {
			t.Fatalf("UDPSealedDatagram AEAD open mismatch: opened=%v got %x, want %x", opened, pt, payload)
		}

		// Also verify UDPPeerFrame against udp_native.go's 9-byte header layout (from(4) + wireFrame) for built-in channels.
		peerCh := Channel(rawCh % 3)
		wireFrame := encodeWireFrame(peerCh, seq, payload)
		wantPeer := make([]byte, 4+len(wireFrame))
		binary.BigEndian.PutUint32(wantPeer[0:4], peer)
		copy(wantPeer[4:], wireFrame)
		gotPeer := wire.AppendUDPPeerFrame(nil, &wire.UDPPeerFrame{
			From:    peer,
			Channel: wire.Channel(peerCh),
			Seq:     seq,
			Payload: payload,
		})
		if !bytes.Equal(gotPeer, wantPeer) {
			t.Fatalf("UDPPeerFrame encode mismatch")
		}
		var decPeer wire.UDPPeerFrame
		if n, err := wire.DecodeUDPPeerFrame(wantPeer, &decPeer); err != nil || n != len(wantPeer) || decPeer.From != peer || Channel(decPeer.Channel) != peerCh || decPeer.Seq != seq || !bytes.Equal(decPeer.Payload, payload) {
			t.Fatalf("UDPPeerFrame decode mismatch")
		}

		// Verify UDPReliablePayload, UDPAckPayload, and UDPFragmentPayload against generated wire codecs.
		relSeq := seq
		if relSeq == 0 {
			relSeq = 1
		}
		fragCount := uint16(1 + int(typIdx)%maxUDPFragments)
		fragIdx := uint16(int(rawCh) % int(fragCount))
		wantRel := encodeUDPReliablePayload(relSeq, fragIdx, fragCount, payload)
		gotRel := wire.AppendUDPReliablePayload(nil, &wire.UDPReliablePayload{
			RelSeq: relSeq, FragIndex: fragIdx, FragCount: fragCount, Data: payload,
		})
		if !bytes.Equal(gotRel, wantRel) {
			t.Fatalf("UDPReliablePayload encode mismatch: got %x, want %x", gotRel, wantRel)
		}
		var decRel wire.UDPReliablePayload
		if n, err := wire.DecodeUDPReliablePayload(wantRel, &decRel); err != nil || n != len(wantRel) || decRel.RelSeq != relSeq || decRel.FragIndex != fragIdx || decRel.FragCount != fragCount || !bytes.Equal(decRel.Data, payload) {
			t.Fatalf("UDPReliablePayload decode mismatch")
		}

		mask := uint64(peer)<<32 | uint64(seq)
		wantAck := encodeUDPAckPayload(relSeq, mask)
		gotAck := wire.AppendUDPAckPayload(nil, &wire.UDPAckPayload{Next: relSeq, Mask: mask})
		if !bytes.Equal(gotAck, wantAck) {
			t.Fatalf("UDPAckPayload encode mismatch")
		}
		var decAck wire.UDPAckPayload
		if n, err := wire.DecodeUDPAckPayload(wantAck, &decAck); err != nil || n != len(wantAck) || decAck.Next != relSeq || decAck.Mask != mask {
			t.Fatalf("UDPAckPayload decode mismatch")
		}

		wantFrag := encodeUDPFragmentPayload(relSeq, fragIdx, fragCount, payload)
		gotFrag := wire.AppendUDPFragmentPayload(nil, &wire.UDPFragmentPayload{
			MsgID: relSeq, FragIndex: fragIdx, FragCount: fragCount, Data: payload,
		})
		if !bytes.Equal(gotFrag, wantFrag) {
			t.Fatalf("UDPFragmentPayload encode mismatch")
		}
		var decFrag wire.UDPFragmentPayload
		if n, err := wire.DecodeUDPFragmentPayload(wantFrag, &decFrag); err != nil || n != len(wantFrag) || decFrag.MsgID != relSeq || decFrag.FragIndex != fragIdx || decFrag.FragCount != fragCount || !bytes.Equal(decFrag.Data, payload) {
			t.Fatalf("UDPFragmentPayload decode mismatch")
		}

		ts := uint64(peer)<<32 | uint64(seq)
		wantPing := encodeUDPPingPayload(ts)
		gotPing := wire.AppendUDPPingPayload(nil, &wire.UDPPingPayload{TimestampNs: ts})
		if !bytes.Equal(gotPing, wantPing) {
			t.Fatalf("UDPPingPayload encode mismatch")
		}
		var decPing wire.UDPPingPayload
		if n, err := wire.DecodeUDPPingPayload(wantPing, &decPing); err != nil || n != len(wantPing) || decPing.TimestampNs != ts {
			t.Fatalf("UDPPingPayload decode mismatch")
		}

		// Verify UDPPackedPayload against generated wire codec.
		if len(payload) <= 0xFFFF {
			wantPacked := encodeUDPPackedPayload(
				nil,
				[]udpPackedAck{{ch: ch, next: relSeq, mask: mask}},
				[]udpPackedItem{{typ: udpReliable, rawCh: byte(ch), body: payload}},
			)
			gotPacked := wire.AppendUDPPackedPayload(nil, &wire.UDPPackedPayload{
				Acks:  []wire.UDPPackedAck{{Channel: uint8(ch), Next: relSeq, Mask: mask}},
				Items: []wire.UDPPackedItem{{Type: wire.UDPDatagramTypeReliable, Channel: uint8(ch), Body: payload}},
			})
			if !bytes.Equal(gotPacked, wantPacked) {
				t.Fatalf("UDPPackedPayload encode mismatch: got %x, want %x", gotPacked, wantPacked)
			}
			var decPacked wire.UDPPackedPayload
			if n, err := wire.DecodeUDPPackedPayload(wantPacked, &decPacked); err != nil || n != len(wantPacked) || len(decPacked.Acks) != 1 || len(decPacked.Items) != 1 || Channel(decPacked.Acks[0].Channel) != ch || decPacked.Acks[0].Next != relSeq || decPacked.Acks[0].Mask != mask || !bytes.Equal(decPacked.Items[0].Body, payload) {
				t.Fatalf("UDPPackedPayload decode mismatch: err=%v n=%d/%d", err, n, len(wantPacked))
			}
			acks, items, ok := decodeUDPPackedPayload(wantPacked)
			if !ok || len(acks) != 1 || len(items) != 1 || acks[0].ch != ch || acks[0].next != relSeq || acks[0].mask != mask || !bytes.Equal(items[0].body, payload) {
				t.Fatalf("decodeUDPPackedPayload mismatch: ok=%v", ok)
			}
		}
	})
}
