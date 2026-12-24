package netplay

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestFastRetransmitAfterThreeLaterAcks(t *testing.T) {
	var s reliableStream
	s.init(reliableMaxBuffered)
	base := time.Unix(1_700_000_000, 0)
	for i := uint32(1); i <= 6; i++ {
		s.enqueue(base, func(seq uint32) []byte {
			return []byte{byte(seq)}
		})
	}
	// Ack 1, SACK 3 and 4: only 2 later acks, must not fast-retransmit 2 yet.
	res := s.ack(2, 0b11, base.Add(10*time.Millisecond))
	if res.fastRetransmits != 0 {
		t.Fatalf("2 later SACKs triggered %d fast retransmits, want 0", res.fastRetransmits)
	}
	// SACK 5: 3rd later ack triggers fast retransmit on 2 immediately (well before 200ms RTO).
	res = s.ack(2, 0b111, base.Add(20*time.Millisecond))
	if res.fastRetransmits != 1 || res.lostSeq != 2 {
		t.Fatalf("3 later SACKs = %+v, want fastRetransmits=1 lostSeq=2", res)
	}
	var retx []uint32
	s.forEachRetransmit(base.Add(20*time.Millisecond), 10, func(seg *reliableSegment) bool {
		retx = append(retx, seg.seq)
		return true
	})
	if !slices.Equal(retx, []uint32{2}) {
		t.Fatalf("fast retransmitted seqs = %v, want [2]", retx)
	}
	// SACK 6 (which was already in flight <= sendSeq=6 when 2 was fast-retransmitted) must not trigger a duplicate fast retransmit.
	res = s.ack(2, 0b1111, base.Add(25*time.Millisecond))
	if res.fastRetransmits != 0 {
		t.Fatalf("4th SACK in same flight triggered %d extra fast retransmits, want 0", res.fastRetransmits)
	}
}

func TestPacedUDPOver2Mbit50ms1PctLoss5MBWith60HzUnreliable(t *testing.T) {
	for _, tc := range []struct {
		name        string
		initialRate int64
	}{
		{name: "default_256kib", initialRate: 256 << 10},
		{name: "overshoot_1mib", initialRate: 1 << 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const (
				linkBandwidth = 250_000 // 2 Mbit/s in bytes/s
				oneWayLatency = 50 * time.Millisecond
				totalPayload  = 5 << 20 // 5 MiB
				chunkSize     = 1024
				tickStep      = 10 * time.Millisecond
			)
			hub := NewLoopbackHub(LoopbackConfig{
				Latency:       oneWayLatency,
				LossRate:      0.01,
				Bandwidth:     linkBandwidth,
				MaxQueueBytes: 64 << 10,
				Seed:          1715,
			})
			cTx := hub.AddPeer(2)
			sTx := hub.AddPeer(1)

			var c2sKey, s2cKey [32]byte
			for i := range 32 {
				c2sKey[i] = byte(i + 1)
				s2cKey[i] = byte(i + 101)
			}
			cSend := newUDPCipher(c2sKey)
			sRecv := newUDPCipher(c2sKey)
			sSend := newUDPCipher(s2cKey)
			cRecv := newUDPCipher(s2cKey)

			chCfg := ChannelConfig{MTU: DefaultMTU}
			congCfg := CongestionConfig{
				RateMin:     32 << 10,
				RateMax:     8 << 20,
				InitialRate: tc.initialRate,
				MTU:         DefaultMTU,
			}

			var cState, sState udpPeerState
			cState.initPacer(congCfg, chCfg)
			sState.initPacer(congCfg, chCfg)

			var cSeq, sSeq uint32
			var cReplay, sReplay replayWindow
			var sInbox, cInbox packetQueue
			baseNow := time.Unix(1_700_000_000, 0)
			nowFn := func() time.Time { return baseNow.Add(hub.Now()) }

			var wireRelSent, uniqueRelSent uint64
			transmit := func(fromClient bool, dgrams [][]byte) {
				for _, dg := range dgrams {
					if fromClient {
						_ = cTx.Send(1, ChannelUnreliable, dg)
					} else {
						_ = sTx.Send(2, ChannelUnreliable, dg)
					}
				}
			}
			// Use a non-mutating inspect cipher to count exact reliable items sent on wire (including coalesced & retransmitted).
			inspectOpen := newUDPCipher(c2sKey)
			countClientWire := func(dgrams [][]byte) {
				for _, dg := range dgrams {
					hdr, ok := parseSealed(dg)
					if !ok {
						continue
					}
					if hdr.typ == udpReliable {
						wireRelSent++
						continue
					}
					if hdr.typ == udpPacked {
						if pt, valid := inspectOpen.open(nil, udpDirClientToServer, dg); valid {
							if _, items, decOK := decodeUDPPackedPayload(pt); decOK {
								for _, it := range items {
									if it.typ == udpReliable {
										wireRelSent++
									}
								}
							}
						}
					}
				}
			}

			totalChunks := totalPayload / chunkSize
			nextChunk := 0
			var relDeliveredBytes int64
			var expectedIdx uint32

			var unrelSent int
			var unrelRecv int
			var maxAddedLatency time.Duration
			var sumAddedLatency time.Duration
			var nextUnrelAt time.Duration

			var observedRateInFlight int64
			var observedQueueInFlight int64
			var observedDrainInFlight time.Duration

			chunkBuf := make([]byte, chunkSize)
			const maxTicks = 4500 // 45s simulated ceiling
			for tick := 0; tick < maxTicks && relDeliveredBytes < totalPayload; tick++ {
				now := nowFn()

				// Top up client reliable queue up to window headroom.
				for nextChunk < totalChunks {
					binary.BigEndian.PutUint32(chunkBuf[0:4], uint32(nextChunk))
					for i := 4; i < chunkSize; i++ {
						chunkBuf[i] = byte((nextChunk + i) & 0xff)
					}
					err := cState.enqueueSend(ChannelReliableOrdered, chunkBuf, false, chCfg, &cSeq)
					if errors.Is(err, ErrReliableBacklog) {
						break
					}
					if err != nil {
						t.Fatalf("enqueueSend chunk %d: %v", nextChunk, err)
					}
					uniqueRelSent++
					nextChunk++
				}

				// 60 Hz unreliable stream (~16.67ms period).
				if hub.Now() >= nextUnrelAt {
					var u [64]byte
					binary.BigEndian.PutUint64(u[0:8], uint64(hub.Now()))
					if err := cState.enqueueSend(ChannelUnreliable, u[:], false, chCfg, &cSeq); err != nil {
						t.Fatalf("enqueueSend unrel: %v", err)
					}
					unrelSent++
					nextUnrelAt += time.Second / 60
				}

				if observedQueueInFlight == 0 && cState.queuedBytes() > 0 {
					observedRateInFlight = cState.sendRate()
					observedQueueInFlight = cState.queuedBytes()
					observedDrainInFlight = cState.drainTime()
				}

				if out := cState.pollSend(now, udpDirClientToServer, 2, udpData, udpReliable, udpFragment, udpPacked, &cSeq, &cSend); len(out) > 0 {
					countClientWire(out)
					transmit(true, out)
				}
				if acks := cState.flushIdleAcks(now, udpDirClientToServer, 2, udpAck, &cSeq, &cSend); len(acks) > 0 {
					transmit(true, acks)
				}

				hub.Advance(tickStep)
				now = nowFn()

				// Drain client -> server.
				for {
					pkt, ok := sTx.Recv()
					if !ok {
						break
					}
					hdr, ok := parseSealed(pkt.Payload)
					if !ok || !sReplay.wouldAccept(hdr.seq) {
						continue
					}
					pt, valid := sRecv.open(nil, udpDirClientToServer, pkt.Payload)
					if !valid {
						continue
					}
					sReplay.accept(hdr.seq)
					switch hdr.typ {
					case udpData:
						sState.handleData(hdr.ch, hdr.seq, pt, 2, chCfg, sInbox.push)
					case udpReliable:
						sState.handleReliableAt(hdr.ch, pt, false, 2, chCfg, now, maxUDPPayloadSize, nil, nil, func(p Packet) bool { sInbox.push(p); return true })
					case udpAck:
						sState.handleAck(hdr.ch, hdr.seq, pt, chCfg, now)
					case udpPacked:
						sState.handlePacked(hdr.seq, pt, 2, chCfg, now, maxUDPPayloadSize, udpData, udpReliable, udpFragment, nil, nil, func(p Packet) bool { sInbox.push(p); return true })
					}
				}

				// Server pumps acks / packets back.
				if out := sState.pumpPaced(2, chCfg, now, udpDirServerToClient, 2, udpServerData, udpServerReliable, udpServerFragment, udpServerAck, udpServerPacked, &sSeq, &sSend, maxUDPPayloadSize, nil, nil, func(p Packet) bool { sInbox.push(p); return true }); len(out) > 0 {
					transmit(false, out)
				}

				// Drain server -> client.
				for {
					pkt, ok := cTx.Recv()
					if !ok {
						break
					}
					hdr, ok := parseSealed(pkt.Payload)
					if !ok || !cReplay.wouldAccept(hdr.seq) {
						continue
					}
					pt, valid := cRecv.open(nil, udpDirServerToClient, pkt.Payload)
					if !valid {
						continue
					}
					cReplay.accept(hdr.seq)
					switch hdr.typ {
					case udpServerData:
						cState.handleData(hdr.ch, hdr.seq, pt, 1, chCfg, cInbox.push)
					case udpServerReliable:
						cState.handleReliableAt(hdr.ch, pt, false, 1, chCfg, now, maxUDPPayloadSize, nil, nil, func(p Packet) bool { cInbox.push(p); return true })
					case udpServerAck:
						cState.handleAck(hdr.ch, hdr.seq, pt, chCfg, now)
					case udpServerPacked:
						cState.handlePacked(hdr.seq, pt, 1, chCfg, now, maxUDPPayloadSize, udpServerData, udpServerReliable, udpServerFragment, nil, nil, func(p Packet) bool { cInbox.push(p); return true })
					}
				}

				// Consume server inbox and measure goodput + unreliable added latency.
				for {
					pkt, ok := sInbox.pop()
					if !ok {
						break
					}
					switch pkt.Channel {
					case ChannelReliableOrdered:
						gotIdx := binary.BigEndian.Uint32(pkt.Payload[0:4])
						if gotIdx != expectedIdx || len(pkt.Payload) != chunkSize {
							t.Fatalf("reliable order/size mismatch: got idx=%d len=%d, want idx=%d len=%d", gotIdx, len(pkt.Payload), expectedIdx, chunkSize)
						}
						expectedIdx++
						relDeliveredBytes += int64(len(pkt.Payload))
					case ChannelUnreliable:
						sentAt := time.Duration(binary.BigEndian.Uint64(pkt.Payload[0:8]))
						added := hub.Now() - sentAt - oneWayLatency
						if added < 0 {
							added = 0
						}
						if added > maxAddedLatency {
							maxAddedLatency = added
						}
						sumAddedLatency += added
						unrelRecv++
					}
				}
			}

			if relDeliveredBytes != totalPayload {
				t.Fatalf("delivered %d/%d bytes in %v", relDeliveredBytes, totalPayload, hub.Now())
			}
			elapsed := hub.Now()
			goodput := float64(relDeliveredBytes) / elapsed.Seconds()
			meanAddedLatency := sumAddedLatency / time.Duration(max(1, unrelRecv))
			retxRatio := float64(wireRelSent-uniqueRelSent) / float64(uniqueRelSent)

			t.Logf("elapsed=%v goodput=%.0f B/s (%.1f%% of 2Mbit/s) unrel=%d/%d meanAdded=%v maxAdded=%v retx=%.2f%% (%d/%d)",
				elapsed, goodput, 100*goodput/linkBandwidth, unrelRecv, unrelSent, meanAddedLatency, maxAddedLatency, 100*retxRatio, wireRelSent-uniqueRelSent, uniqueRelSent)

			if !(goodput >= 0.80*linkBandwidth) {
				t.Fatalf("goodput = %.0f B/s (%.1f%%), want >= 80%% (%.0f B/s)", goodput, 100*goodput/linkBandwidth, 0.80*linkBandwidth)
			}
			if maxAddedLatency >= 100*time.Millisecond {
				t.Fatalf("unreliable max added latency = %v (mean %v), want < 100ms", maxAddedLatency, meanAddedLatency)
			}
			if !(retxRatio < 0.05) {
				t.Fatalf("retransmit ratio = %.2f%%, want < 5%%", 100*retxRatio)
			}
			if observedRateInFlight <= 0 || observedQueueInFlight <= 0 || observedDrainInFlight <= 0 {
				t.Fatalf("expected non-zero in-flight rate/queue/drain: rate=%d queue=%d drain=%v", observedRateInFlight, observedQueueInFlight, observedDrainInFlight)
			}
		})
	}
}

func TestPacedRelayOver2Mbit50ms1PctLoss5MBWith60HzUnreliable(t *testing.T) {
	const (
		linkBandwidth = 250_000
		oneWayLatency = 50 * time.Millisecond
		totalPayload  = 5 << 20
		chunkSize     = 1024
		tickStep      = 10 * time.Millisecond
	)
	hub := NewLoopbackHub(LoopbackConfig{
		Latency:       oneWayLatency,
		LossRate:      0.01,
		Bandwidth:     linkBandwidth,
		MaxQueueBytes: 64 << 10,
		Seed:          1716,
	})
	baseNow := time.Unix(1_700_000_000, 0)
	nowFn := func() time.Time { return baseNow.Add(hub.Now()) }

	rawA := hub.AddPeer(2)
	rawB := hub.AddPeer(3)

	// Wrap rawA/rawB in tiny relay-frame adapters so RelayTransport sends peer-to-peer through LoopbackHub.
	wrap := func(tx *LoopbackTransport, other PeerID) Transport {
		return &loopbackRelayAdapter{tx: tx, other: other}
	}
	congCfg := DefaultCongestionConfig
	rtA := NewRelayTransport(wrap(rawA, 3), RelayTransportConfig{Now: nowFn, Congestion: congCfg})
	rtB := NewRelayTransport(wrap(rawB, 2), RelayTransportConfig{Now: nowFn, Congestion: congCfg})

	// Seed membership [2, 3].
	membersFrame := encodeRelayMembers(1, []PeerID{2, 3})
	rtA.mu.Lock()
	rtA.ingestLocked(membersFrame, nowFn())
	rtA.mu.Unlock()
	rtB.mu.Lock()
	rtB.ingestLocked(membersFrame, nowFn())
	rtB.mu.Unlock()

	totalChunks := totalPayload / chunkSize
	nextChunk := 0
	var relDeliveredBytes int64
	var expectedIdx uint32
	var unrelSent, unrelRecv int
	var maxAddedLatency time.Duration
	var nextUnrelAt time.Duration
	chunkBuf := make([]byte, chunkSize)

	for tick := 0; tick < 4500 && relDeliveredBytes < totalPayload; tick++ {
		for nextChunk < totalChunks {
			binary.BigEndian.PutUint32(chunkBuf[0:4], uint32(nextChunk))
			err := rtA.Send(3, ChannelReliableOrdered, chunkBuf)
			if errors.Is(err, ErrRelayBacklog) {
				break
			}
			if err != nil {
				t.Fatalf("rtA.Send chunk %d: %v", nextChunk, err)
			}
			nextChunk++
		}
		if hub.Now() >= nextUnrelAt {
			var u [64]byte
			binary.BigEndian.PutUint64(u[0:8], uint64(hub.Now()))
			if err := rtA.Send(3, ChannelUnreliable, u[:]); err != nil {
				t.Fatalf("rtA.Send unrel: %v", err)
			}
			unrelSent++
			nextUnrelAt += time.Second / 60
		}

		// Pump paced sends on A and B.
		_, _ = rtA.Recv()
		hub.Advance(tickStep)
		for {
			pkt, ok := rtB.Recv()
			if !ok {
				break
			}
			switch pkt.Channel {
			case ChannelReliableOrdered:
				gotIdx := binary.BigEndian.Uint32(pkt.Payload[0:4])
				if gotIdx != expectedIdx {
					t.Fatalf("relay reliable mismatch: got %d, want %d", gotIdx, expectedIdx)
				}
				expectedIdx++
				relDeliveredBytes += int64(len(pkt.Payload))
			case ChannelUnreliable:
				sentAt := time.Duration(binary.BigEndian.Uint64(pkt.Payload[0:8]))
				added := hub.Now() - sentAt - oneWayLatency
				if added > maxAddedLatency {
					maxAddedLatency = added
				}
				unrelRecv++
			}
		}
	}

	if relDeliveredBytes != totalPayload {
		t.Fatalf("relay delivered %d/%d bytes in %v", relDeliveredBytes, totalPayload, hub.Now())
	}
	goodput := float64(relDeliveredBytes) / hub.Now().Seconds()
	st, ok := rtA.LinkStats(3)
	if !ok || st.SendRate <= 0 {
		t.Fatalf("rtA.LinkStats(3) = (%+v, %v)", st, ok)
	}
	if !(goodput >= 0.80*linkBandwidth) {
		t.Fatalf("relay goodput = %.0f B/s (%.1f%%), want >= 80%%", goodput, 100*goodput/linkBandwidth)
	}
	if maxAddedLatency >= 100*time.Millisecond {
		t.Fatalf("relay unreliable max added latency = %v, want < 100ms", maxAddedLatency)
	}
	if !(st.Loss < 0.05) {
		t.Fatalf("relay loss/retransmit ratio = %.2f%%, want < 5%%", 100*st.Loss)
	}
}

type loopbackRelayAdapter struct {
	tx    *LoopbackTransport
	other PeerID
}

func (a *loopbackRelayAdapter) Send(_ PeerID, ch Channel, payload []byte) error {
	_, body, ok := decodeRelayFrame(payload)
	if !ok {
		return ErrInvalidPacket
	}
	return a.tx.Send(a.other, ch, encodeRelayFrame(a.tx.LocalID(), body))
}
func (a *loopbackRelayAdapter) Recv() (Packet, bool) { return a.tx.Recv() }
func (a *loopbackRelayAdapter) LocalID() PeerID      { return a.tx.LocalID() }
func (a *loopbackRelayAdapter) Peers() []PeerID      { return []PeerID{a.other} }
func (a *loopbackRelayAdapter) Close() error         { return a.tx.Close() }

func Test60HzReliableStreamPacketCountRatio(t *testing.T) {
	hub := NewLoopbackHub(LoopbackConfig{
		Latency: 25 * time.Millisecond,
		Seed:    99,
	})
	rawA := hub.AddPeer(2)
	rawB := hub.AddPeer(3)
	baseNow := time.Unix(1_700_000_000, 0)
	nowFn := func() time.Time { return baseNow.Add(hub.Now()) }

	rtA := NewRelayTransport(&loopbackRelayAdapter{tx: rawA, other: 3}, RelayTransportConfig{Now: nowFn, Congestion: DefaultCongestionConfig})
	rtB := NewRelayTransport(&loopbackRelayAdapter{tx: rawB, other: 2}, RelayTransportConfig{Now: nowFn, Congestion: DefaultCongestionConfig})
	membersFrame := encodeRelayMembers(1, []PeerID{2, 3})
	rtA.mu.Lock()
	rtA.ingestLocked(membersFrame, nowFn())
	rtA.mu.Unlock()
	rtB.mu.Lock()
	rtB.ingestLocked(membersFrame, nowFn())
	rtB.mu.Unlock()

	const frames = 600 // 10 seconds at 60 Hz
	const step = time.Second / 60
	var gotA, gotB int
	for i := range frames {
		// Standard game loop order: Recv -> Send!
		for {
			if _, ok := rtA.Recv(); !ok {
				break
			}
			gotA++
		}
		for {
			if _, ok := rtB.Recv(); !ok {
				break
			}
			gotB++
		}
		msg := make([]byte, 48)
		binary.BigEndian.PutUint32(msg, uint32(i))
		if err := rtA.Send(3, ChannelReliableOrdered, msg); err != nil {
			t.Fatal(err)
		}
		if err := rtB.Send(2, ChannelReliableOrdered, msg); err != nil {
			t.Fatal(err)
		}
		hub.Advance(step)
	}
	for range 20 {
		for {
			if _, ok := rtA.Recv(); !ok {
				break
			}
			gotA++
		}
		for {
			if _, ok := rtB.Recv(); !ok {
				break
			}
			gotB++
		}
		hub.Advance(step)
	}
	if gotA != frames || gotB != frames {
		t.Fatalf("delivered gotA=%d gotB=%d, want %d each", gotA, gotB, frames)
	}
	stA, _ := rtA.LinkStats(3)
	stB, _ := rtB.LinkStats(2)
	totalWire := stA.PacketsSent + stB.PacketsSent
	totalData := uint64(frames * 2)
	ratio := float64(totalWire) / float64(totalData)
	if !(ratio <= 1.1) {
		t.Fatalf("60 Hz bidirectional reliable packet ratio = %.3f (wire=%d data=%d), want <= 1.100", ratio, totalWire, totalData)
	}
}

func TestCoalescingSmallMessagesUpToMTU(t *testing.T) {
	chCfg := ChannelConfig{MTU: 600}
	congCfg := CongestionConfig{RateMin: 64 << 10, RateMax: 64 << 10, InitialRate: 64 << 10, MTU: 600}
	var sender, receiver udpPeerState
	sender.initPacer(congCfg, chCfg)
	receiver.initPacer(congCfg, chCfg)

	var sSeq uint32
	c := newUDPCipher([32]byte{7, 8, 9})
	now := time.Unix(1_700_000_000, 0)

	// Send message 0 to start pacing interval, then queue 12 small 32-byte reliable messages.
	if err := sender.enqueueSend(ChannelReliableOrdered, bytes.Repeat([]byte{'A'}, 32), false, chCfg, &sSeq); err != nil {
		t.Fatal(err)
	}
	first := sender.pollSend(now, udpDirClientToServer, 2, udpData, udpReliable, udpFragment, udpPacked, &sSeq, &c)
	if len(first) != 1 {
		t.Fatalf("first poll = %d datagrams, want 1", len(first))
	}
	for i := range 12 {
		payload := make([]byte, 32)
		payload[0] = byte(i + 1)
		if err := sender.enqueueSend(ChannelReliableOrdered, payload, false, chCfg, &sSeq); err != nil {
			t.Fatal(err)
		}
	}
	if sender.queuedBytes() != 12*32 {
		t.Fatalf("queuedBytes = %d, want %d", sender.queuedBytes(), 12*32)
	}
	// Advance 50ms so all 12 coalesced messages drain.
	dgrams := sender.pollSend(now.Add(50*time.Millisecond), udpDirClientToServer, 2, udpData, udpReliable, udpFragment, udpPacked, &sSeq, &c)
	if len(dgrams) == 0 || len(dgrams) >= 12 {
		t.Fatalf("expected coalescing into fewer than 12 datagrams, got %d", len(dgrams))
	}
	var delivered [][]byte
	for _, dg := range append(first, dgrams...) {
		if len(dg) > 600 {
			t.Fatalf("coalesced datagram len = %d > MTU 600", len(dg))
		}
		hdr, ok := parseSealed(dg)
		if !ok {
			t.Fatal("parseSealed failed")
		}
		pt, valid := c.open(nil, udpDirClientToServer, dg)
		if !valid {
			t.Fatal("open failed")
		}
		switch hdr.typ {
		case udpReliable:
			receiver.handleReliableAt(hdr.ch, pt, false, 2, chCfg, now, maxUDPPayloadSize, nil, nil, func(p Packet) bool {
				delivered = append(delivered, p.Payload)
				return true
			})
		case udpPacked:
			receiver.handlePacked(hdr.seq, pt, 2, chCfg, now, maxUDPPayloadSize, udpData, udpReliable, udpFragment, nil, nil, func(p Packet) bool {
				delivered = append(delivered, p.Payload)
				return true
			})
		}
	}
	if len(delivered) != 13 {
		t.Fatalf("delivered %d messages, want 13", len(delivered))
	}
	for i := 1; i <= 12; i++ {
		if delivered[i][0] != byte(i) {
			t.Fatalf("delivered[%d][0] = %d, want %d", i, delivered[i][0], i)
		}
	}
}

func TestCongestionUnreliablePolicyDropAndRefuse(t *testing.T) {
	chCfg := ChannelConfig{MTU: 512}
	for _, policy := range []UnreliablePolicy{UnreliableDrop, UnreliableRefuse} {
		var st udpPeerState
		st.initPacer(CongestionConfig{
			RateMin:                 32 << 10,
			RateMax:                 32 << 10,
			InitialRate:             32 << 10,
			MTU:                     512,
			UnreliablePolicy:        policy,
			MaxUnreliableQueueBytes: 1000,
		}, chCfg)
		var seq uint32
		// Queue 3 x 400B unreliable = 1200B -> 3rd goes over 1000B budget.
		if err := st.enqueueSend(ChannelUnreliable, make([]byte, 400), false, chCfg, &seq); err != nil {
			t.Fatal(err)
		}
		if err := st.enqueueSend(ChannelUnreliable, make([]byte, 400), false, chCfg, &seq); err != nil {
			t.Fatal(err)
		}
		err := st.enqueueSend(ChannelUnreliable, make([]byte, 400), false, chCfg, &seq)
		if policy == UnreliableDrop {
			if err != nil {
				t.Fatalf("UnreliableDrop returned %v, want nil", err)
			}
			if st.unrelQueuedBytes != 800 {
				t.Fatalf("unrelQueuedBytes = %d, want 800 (dropped excess)", st.unrelQueuedBytes)
			}
		} else {
			if !errors.Is(err, ErrCongestionBudget) {
				t.Fatalf("UnreliableRefuse returned %v, want ErrCongestionBudget", err)
			}
		}
		// Reliable traffic must still queue and wait (until reliableWindow -> ErrReliableBacklog).
		if err := st.enqueueSend(ChannelReliableOrdered, make([]byte, 400), false, chCfg, &seq); err != nil {
			t.Fatalf("reliable enqueue while unreliable over budget failed: %v", err)
		}
	}
}

func TestLoopbackHubBandwidthQueueAndImpairReliable(t *testing.T) {
	// 1. Bandwidth limit + queue overflow drops + LinkStats telemetry.
	hub := NewLoopbackHub(LoopbackConfig{
		Latency:        10 * time.Millisecond,
		Jitter:         8 * time.Millisecond,
		LossRate:       0.2,
		DuplicateRate:  0.2,
		Bandwidth:      10_000, // 10 KB/s
		MaxQueueBytes:  2000,
		ImpairReliable: true,
		Seed:           123,
	})
	a := hub.AddPeer(1)
	b := hub.AddPeer(2)

	// Send 10 x 500B reliable packets at t=0: queue holds at most 2000B, so some must tail-drop/loss.
	for i := range 10 {
		msg := make([]byte, 500)
		msg[0] = byte(i)
		if err := a.Send(2, ChannelReliableOrdered, msg); err != nil {
			t.Fatal(err)
		}
	}
	st, ok := a.LinkStats(2)
	if !ok || st.SendRate != 10_000 || st.QueuedBytes == 0 || st.DrainTime == 0 {
		t.Fatalf("LinkStats during queued burst = %+v (ok=%v)", st, ok)
	}
	hub.Advance(500 * time.Millisecond)
	var got []byte
	for {
		pkt, ok := b.Recv()
		if !ok {
			break
		}
		got = append(got, pkt.Payload[0])
	}
	if len(got) == 10 && slices.IsSorted(got) {
		t.Fatalf("expected ImpairReliable to drop/dup/reorder some reliable packets, got exact %v", got)
	}

	// 2. ImpairReliable=false via SetConfig restores reliable protection even with LossRate/DuplicateRate/Jitter.
	hub.SetConfig(LoopbackConfig{
		Latency:        10 * time.Millisecond,
		Jitter:         8 * time.Millisecond,
		LossRate:       0.4,
		DuplicateRate:  0.4,
		Bandwidth:      100_000,
		MaxQueueBytes:  100_000,
		ImpairReliable: false,
	})
	for i := range 20 {
		if err := a.Send(2, ChannelReliableOrdered, []byte{byte(i)}); err != nil {
			t.Fatal(err)
		}
	}
	hub.Advance(200 * time.Millisecond)
	var ordered []int
	for {
		pkt, ok := b.Recv()
		if !ok {
			break
		}
		ordered = append(ordered, int(pkt.Payload[0]))
	}
	if len(ordered) != 20 {
		t.Fatalf("with ImpairReliable=false got %d packets, want 20", len(ordered))
	}
	for i, v := range ordered {
		if v != i {
			t.Fatalf("with ImpairReliable=false out of order at %d: got %d", i, v)
		}
	}
}

func TestPackedFrameRejectsZeroItemsAndNestedPacked(t *testing.T) {
	// Zero-item packed frames must be rejected by both UDP and Relay decoders.
	zeroUDP := encodeUDPPackedPayload(nil, []udpPackedAck{{ch: ChannelReliableOrdered, next: 2, mask: 1}}, nil)
	if _, _, ok := decodeUDPPackedPayload(zeroUDP); ok {
		t.Fatal("decodeUDPPackedPayload accepted zero-item frame")
	}
	if _, _, ok := decodeUDPPackedPayload([]byte{0, 0}); ok {
		t.Fatal("decodeUDPPackedPayload accepted empty zero-item frame")
	}
	zeroRelay := encodeRelayPacked([]AckHeader{{Next: 2, Mask: 1}}, nil)
	if _, _, ok := decodeRelayPacked(zeroRelay); ok {
		t.Fatal("decodeRelayPacked accepted zero-item frame")
	}
	if _, _, ok := decodeRelayPacked([]byte{relayBodyPacked, 0, 0}); ok {
		t.Fatal("decodeRelayPacked accepted empty zero-item frame")
	}

	// Nested packed item inside UDPPackedPayload must reject the whole frame before applying ACKs.
	chCfg := ChannelConfig{MTU: DefaultMTU}
	now := time.Unix(1_700_000_000, 0)
	var st udpPeerState
	st.initPacer(DefaultCongestionConfig, chCfg)
	ln := st.pacedLane(ChannelReliableOrdered)
	ln.stream.enqueue(now, func(seq uint32) []byte { return []byte{byte(seq)} })
	nestedUDP := encodeUDPPackedPayload(
		nil,
		[]udpPackedAck{{ch: ChannelReliableOrdered, next: 2, mask: 0}},
		[]udpPackedItem{
			{typ: udpData, rawCh: byte(ChannelUnreliable), body: []byte("ok")},
			{typ: udpPacked, rawCh: byte(ChannelReliableOrdered), body: []byte{0, 0}},
		},
	)
	var delivered int
	st.handlePacked(1, nestedUDP, 2, chCfg, now, maxUDPPayloadSize, udpData, udpReliable, udpFragment, nil, nil, func(Packet) bool {
		delivered++
		return true
	})
	if delivered != 0 || len(ln.stream.unacked) != 1 || st.lastAckSeq[ChannelReliableOrdered] != 0 {
		t.Fatalf("nested udpPacked mutated state: delivered=%d unacked=%d lastAckSeq=%d", delivered, len(ln.stream.unacked), st.lastAckSeq[ChannelReliableOrdered])
	}

	// Nested packed item inside RelayPacked must reject the whole frame before applying ACKs or stats.
	hub := NewLoopbackHub(LoopbackConfig{})
	rawA := hub.AddPeer(2)
	rt := NewRelayTransport(&loopbackRelayAdapter{tx: rawA, other: 3}, RelayTransportConfig{Congestion: DefaultCongestionConfig})
	rt.mu.Lock()
	rt.ingestLocked(encodeRelayMembers(1, []PeerID{2, 3}), now)
	p := rt.peerLocked(3)
	p.enqueue(now, func(seq uint32) []byte { return encodeRelayData(relayBodyReliable, seq, []byte("hello")) })
	nestedRelay := encodeRelayPacked(
		[]AckHeader{{Next: 2, Mask: 0}},
		[]relayPackedItem{
			{kind: relayBodyUnreliable, seq: 1, payload: []byte("ok")},
			{kind: relayBodyPacked, seq: 2, payload: []byte{relayBodyPacked, 0, 0}},
		},
	)
	rt.ingestLocked(encodeRelayFrame(3, nestedRelay), now)
	gotUnacked := len(p.unacked)
	gotPktsRecv := p.packetsRecv
	rt.mu.Unlock()
	if gotUnacked != 1 || gotPktsRecv != 0 {
		t.Fatalf("nested RelayPacked mutated state: unacked=%d packetsRecv=%d", gotUnacked, gotPktsRecv)
	}
}

func TestPacedUDPRuntimeMTUDowngradeDrains(t *testing.T) {
	chCfg := ChannelConfig{MTU: 1200}
	var sender, receiver udpPeerState
	sender.initPacer(CongestionConfig{RateMin: 256 << 10, RateMax: 256 << 10, InitialRate: 256 << 10, MTU: 1200}, chCfg)
	receiver.initPacer(CongestionConfig{RateMin: 256 << 10, RateMax: 256 << 10, InitialRate: 256 << 10, MTU: 1200}, chCfg)

	var sSeq uint32
	c := newUDPCipher([32]byte{11, 22, 33})
	now := time.Unix(1_700_000_000, 0)
	payload := bytes.Repeat([]byte("M"), 900)
	if err := sender.enqueueSend(ChannelReliableOrdered, payload, false, chCfg, &sSeq); err != nil {
		t.Fatal(err)
	}
	// Shrink MTU at runtime below the already-queued 908-byte reliable segment.
	smallChCfg := ChannelConfig{MTU: MinMTU}
	sender.reconfigurePacer(CongestionConfig{RateMin: 256 << 10, RateMax: 256 << 10, InitialRate: 256 << 10, MTU: MinMTU}, smallChCfg)

	dgrams := sender.pollSend(now, udpDirClientToServer, 2, udpData, udpReliable, udpFragment, udpPacked, &sSeq, &c)
	if len(dgrams) != 1 {
		t.Fatalf("pollSend after MTU downgrade = %d datagrams, want 1", len(dgrams))
	}
	if sender.queuedBytes() != 0 {
		t.Fatalf("sender still has %d queuedBytes after downgrade drain", sender.queuedBytes())
	}
	hdr, ok := parseSealed(dgrams[0])
	if !ok || hdr.typ != udpReliable {
		t.Fatalf("expected standalone udpReliable fallback after MTU downgrade, got typ=%#x ok=%v", hdr.typ, ok)
	}
	pt, valid := c.open(nil, udpDirClientToServer, dgrams[0])
	if !valid {
		t.Fatal("open failed")
	}
	var got []byte
	receiver.handleReliableAt(hdr.ch, pt, false, 2, smallChCfg, now, maxUDPPayloadSize, nil, nil, func(p Packet) bool {
		got = p.Payload
		return true
	})
	if !bytes.Equal(got, payload) {
		t.Fatalf("delivered payload len = %d, want %d", len(got), len(payload))
	}
}

func TestRateControllerPerLaneRecoveryIsolation(t *testing.T) {
	var rc rateController
	rc.init(CongestionConfig{RateMin: 32 << 10, RateMax: 1 << 20, InitialRate: 256 << 10, MTU: 1200})
	now := time.Unix(1_700_000_000, 0)

	// Lane 0 enters recovery with sendSeq=5; an ACK on ReliableLane(0) must not clear Lane 0's recovery.
	rc.onLoss(now, ChannelReliableOrdered, 2, 5, false)
	rateAfterLoss := rc.rate
	rc.onAcked(now.Add(10*time.Millisecond), ReliableLane(0), 1200, 100)
	if _, ok := rc.recovery[ChannelReliableOrdered]; !ok {
		t.Fatal("ACK on ReliableLane(0) prematurely cleared ChannelReliableOrdered recovery")
	}
	if rc.rate != rateAfterLoss {
		t.Fatalf("rate ramped during active ChannelReliableOrdered recovery: got %.0f, want %.0f", rc.rate, rateAfterLoss)
	}

	// ReliableLane(0) enters recovery at sendSeq=1000; an RTO on ChannelReliableOrdered at lostSeq=2 must still trigger backoff.
	rc.onAcked(now.Add(20*time.Millisecond), ChannelReliableOrdered, 1200, 5)
	rc.onLoss(now.Add(100*time.Millisecond), ReliableLane(0), 995, 1000, false)
	rateBeforeRTO := rc.rate
	rc.onLoss(now.Add(110*time.Millisecond), ChannelReliableOrdered, 2, 6, true)
	if !(rc.rate < rateBeforeRTO) {
		t.Fatalf("RTO on ChannelReliableOrdered was suppressed by ReliableLane(0) recoverySeq: before=%.0f after=%.0f", rateBeforeRTO, rc.rate)
	}
}

func TestRelaySetCongestionConfigZeroDrainsQueuedMessages(t *testing.T) {
	hub := NewLoopbackHub(LoopbackConfig{})
	rawA := hub.AddPeer(2)
	rawB := hub.AddPeer(3)
	baseNow := time.Unix(1_700_000_000, 0)
	nowFn := func() time.Time { return baseNow.Add(hub.Now()) }

	rtA := NewRelayTransport(&loopbackRelayAdapter{tx: rawA, other: 3}, RelayTransportConfig{
		Now:        nowFn,
		Congestion: CongestionConfig{RateMin: 32 << 10, RateMax: 32 << 10, InitialRate: 32 << 10, MTU: 1200},
	})
	rtB := NewRelayTransport(&loopbackRelayAdapter{tx: rawB, other: 2}, RelayTransportConfig{Now: nowFn})
	membersFrame := encodeRelayMembers(1, []PeerID{2, 3})
	rtA.mu.Lock()
	rtA.ingestLocked(membersFrame, nowFn())
	rtA.mu.Unlock()
	rtB.mu.Lock()
	rtB.ingestLocked(membersFrame, nowFn())
	rtB.mu.Unlock()

	for i := range 5 {
		msg := bytes.Repeat([]byte{byte(i)}, 800)
		if err := rtA.Send(3, ChannelReliableOrdered, msg); err != nil {
			t.Fatal(err)
		}
	}
	// Disable congestion control while messages remain queued in relPending.
	rtA.SetCongestionConfig(CongestionConfig{})
	if err := rtA.Send(3, ChannelReliableOrdered, bytes.Repeat([]byte{5}, 800)); err != nil {
		t.Fatal(err)
	}
	hub.Advance(20 * time.Millisecond)
	var got []byte
	for {
		pkt, ok := rtB.Recv()
		if !ok {
			break
		}
		got = append(got, pkt.Payload[0])
	}
	if !slices.Equal(got, []byte{0, 1, 2, 3, 4, 5}) {
		t.Fatalf("delivered after SetCongestionConfig(zero) = %v, want [0 1 2 3 4 5]", got)
	}
}
