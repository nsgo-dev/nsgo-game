package netplay

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"math"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
)

func TestCompressionRoundTrip(t *testing.T) {
	raw := bytes.Repeat([]byte("state"), 100)
	c, ok, err := CompressPayload(CompressionConfig{MinSize: 8}, raw)
	if err != nil || !ok {
		t.Fatal(err, ok)
	}
	if len(c) >= len(raw) {
		t.Fatalf("compressed len %d >= raw len %d", len(c), len(raw))
	}
	got, err := DecompressPayload(c, 10000)
	if err != nil || !bytes.Equal(got, raw) {
		t.Fatal(err)
	}
}

func TestCompressionConfigValidateAndEdgeCases(t *testing.T) {
	bad := []CompressionConfig{
		{MinSize: -1},
		{MaxInflated: -1},
		{Level: -1},
		{Level: 10},
	}
	for _, cfg := range bad {
		if err := cfg.Validate(); err == nil {
			t.Fatalf("Validate(%+v) = nil, want error", cfg)
		}
		if _, _, err := CompressPayload(cfg, []byte("hello world hello world")); err == nil {
			t.Fatalf("CompressPayload(%+v) = nil error, want error", cfg)
		}
	}

	// Below MinSize: returned uncompressed without expanding.
	small := []byte("tiny")
	out, compressed, err := CompressPayload(CompressionConfig{MinSize: 64}, small)
	if err != nil || compressed || !bytes.Equal(out, small) {
		t.Fatalf("small payload: compressed=%v err=%v out=%q", compressed, err, out)
	}

	// High-entropy incompressible payload: never expands.
	rng := rand.New(rand.NewPCG(1, 2))
	incomp := make([]byte, 2048)
	for i := range incomp {
		incomp[i] = byte(rng.Uint32())
	}
	out, compressed, err = CompressPayload(CompressionConfig{MinSize: 64, Level: flate.BestSpeed}, incomp)
	if err != nil || compressed || !bytes.Equal(out, incomp) {
		t.Fatalf("incompressible payload: compressed=%v err=%v len=%d", compressed, err, len(out))
	}

	// Multiple compression levels and oversized payload (> maxPooledCompressBuf) round-trip without buffer aliasing.
	largeA := bytes.Repeat([]byte("entity-alpha-0001"), 6000)
	largeB := bytes.Repeat([]byte("entity-bravo-0002"), 6000)
	for _, level := range []int{0, 1, 6, 9} {
		cA, okA, errA := CompressPayload(CompressionConfig{MinSize: 64, Level: level}, largeA)
		cB, okB, errB := CompressPayload(CompressionConfig{MinSize: 64, Level: level}, largeB)
		if errA != nil || !okA || errB != nil || !okB {
			t.Fatalf("level %d compress failed: A=(%v,%v) B=(%v,%v)", level, okA, errA, okB, errB)
		}
		dA, err := DecompressPayload(cA, len(largeA))
		if err != nil || !bytes.Equal(dA, largeA) {
			t.Fatalf("level %d decompress A failed: err=%v len=%d", level, err, len(dA))
		}
		dB, err := DecompressPayload(cB, len(largeB))
		if err != nil || !bytes.Equal(dB, largeB) {
			t.Fatalf("level %d decompress B failed: err=%v len=%d", level, err, len(dB))
		}
		if !bytes.Equal(dA, largeA) {
			t.Fatalf("level %d buffer aliasing corrupted dA after decompressing dB", level)
		}
	}
}

func TestDecompressionBombRefused(t *testing.T) {
	bombRaw := make([]byte, 2<<20) // 2 MiB of zeros compresses to ~2 KiB
	bomb, ok, err := CompressPayload(CompressionConfig{MinSize: 16}, bombRaw)
	if err != nil || !ok {
		t.Fatalf("compress bomb: ok=%v err=%v", ok, err)
	}
	if len(bomb) > 8192 {
		t.Fatalf("expected tiny compressed bomb, got %d bytes", len(bomb))
	}

	if _, err := DecompressPayload(bomb, 4096); !errors.Is(err, ErrDecompressionLimit) {
		t.Fatalf("DecompressPayload bomb err = %v, want ErrDecompressionLimit", err)
	}
	if _, err := DecompressPayload(bomb, -1); err == nil {
		t.Fatalf("DecompressPayload negative max = nil, want error")
	}
	// Truncated / malformed deflate stream fails cleanly.
	if _, err := DecompressPayload(bomb[:len(bomb)/2], 1<<20); err == nil {
		t.Fatalf("DecompressPayload truncated = nil, want error")
	}
	if _, err := DecompressPayload([]byte{0xff, 0xff, 0xff}, 1024); err == nil {
		t.Fatalf("DecompressPayload corrupt = nil, want error")
	}
	// math.MaxInt cap must not overflow int64(max)+1.
	smallRaw := bytes.Repeat([]byte("maxint-cap-"), 20)
	smallComp, ok, err := CompressPayload(CompressionConfig{MinSize: 8}, smallRaw)
	if err != nil || !ok {
		t.Fatalf("compress smallRaw: ok=%v err=%v", ok, err)
	}
	gotMax, err := DecompressPayload(smallComp, math.MaxInt)
	if err != nil || !bytes.Equal(gotMax, smallRaw) {
		t.Fatalf("DecompressPayload(math.MaxInt) = (%d bytes, %v), want %d bytes", len(gotMax), err, len(smallRaw))
	}
}

func TestWSMessageDeflateRFC7692Vectors(t *testing.T) {
	// RFC 7692 §7.2.3.1 example: "Hello" -> 0xf2 0x48 0xcd 0xc9 0xc9 0x07 0x00.
	helloVec := []byte{0xf2, 0x48, 0xcd, 0xc9, 0xc9, 0x07, 0x00}
	got, err := decompressWSMessage(helloVec, 64)
	if err != nil || string(got) != "Hello" {
		t.Fatalf("RFC 7692 Hello vector = (%q, %v), want (\"Hello\", nil)", got, err)
	}

	// RFC 7692 §7.2.3.5 example: "Hello" using BFINAL=1 block + trailing 0x00 empty stored block header.
	bfinalVec := []byte{0xf3, 0x48, 0xcd, 0xc9, 0xc9, 0x07, 0x00, 0x00}
	gotBF, err := decompressWSMessage(bfinalVec, 64)
	if err != nil || string(gotBF) != "Hello" {
		t.Fatalf("RFC 7692 BFINAL=1 Hello vector = (%q, %v), want (\"Hello\", nil)", gotBF, err)
	}

	// Unstripped 0x00 0x00 0xff 0xff tail is rejected (RFC 7692 §7.2.2 appending a second tail produces a corrupt stored block).
	unstripped := append(append([]byte(nil), helloVec...), 0x00, 0x00, 0xff, 0xff)
	if _, err := decompressWSMessage(unstripped, 64); err == nil {
		t.Fatalf("expected unstripped sync-flush tail to fail decompression")
	}

	// Trailing corrupt byte after unstripped 0x00 0x00 0xff 0xff tail is rejected.
	trailingCorrupt := append(append([]byte(nil), unstripped...), 0xff)
	if _, err := decompressWSMessage(trailingCorrupt, 64); err == nil {
		t.Fatalf("expected trailing corrupt byte after sync-flush tail to fail decompression")
	}

	// RFC 7692 §7.2.3.6 example: empty message -> 0x00.
	emptyGot, err := decompressWSMessage([]byte{0x00}, 64)
	if err != nil || len(emptyGot) != 0 {
		t.Fatalf("RFC 7692 empty vector = (%x, %v), want empty", emptyGot, err)
	}

	// Zero-length RSV1 payload is invalid.
	if _, err := decompressWSMessage(nil, 64); !errors.Is(err, ErrInvalidPacket) {
		t.Fatalf("empty compressed payload err = %v, want ErrInvalidPacket", err)
	}

	// Round-trip + decompression bomb cap.
	cfg := CompressionConfig{Enabled: true, MinSize: 16}
	raw := bytes.Repeat([]byte("snapshot-frame-"), 200)
	comp, ok := compressWSMessage(cfg, raw)
	if !ok || len(comp) >= len(raw) {
		t.Fatalf("compressWSMessage ok=%v len=%d/%d", ok, len(comp), len(raw))
	}
	inflated, err := decompressWSMessage(comp, len(raw))
	if err != nil || !bytes.Equal(inflated, raw) {
		t.Fatalf("decompressWSMessage round-trip: err=%v match=%v", err, bytes.Equal(inflated, raw))
	}
	if _, err := decompressWSMessage(comp, len(raw)-1); !errors.Is(err, ErrDecompressionLimit) {
		t.Fatalf("decompressWSMessage bomb err = %v, want ErrDecompressionLimit", err)
	}
}

func TestCompressionPoolConcurrent(t *testing.T) {
	cfg := CompressionConfig{Enabled: true, MinSize: 32, Level: flate.BestSpeed}
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			payload := bytes.Repeat([]byte{byte('a' + id), 'x', 'y', 'z'}, 200)
			for range 64 {
				comp, ok, err := CompressPayload(cfg, payload)
				if err != nil || !ok {
					t.Errorf("CompressPayload failed: ok=%v err=%v", ok, err)
					return
				}
				got, err := DecompressPayload(comp, len(payload))
				if err != nil || !bytes.Equal(got, payload) {
					t.Errorf("DecompressPayload mismatch: err=%v", err)
					return
				}
				wsComp, wsOK := compressWSMessage(cfg, payload)
				if !wsOK {
					t.Errorf("compressWSMessage returned ok=false")
					return
				}
				wsGot, err := decompressWSMessage(wsComp, len(payload))
				if err != nil || !bytes.Equal(wsGot, payload) {
					t.Errorf("decompressWSMessage mismatch: err=%v", err)
					return
				}
			}
		}(g)
	}
	wg.Wait()
}

func FuzzDecompressPayload(f *testing.F) {
	raw := bytes.Repeat([]byte("world-state-tick"), 32)
	if c, ok, err := CompressPayload(CompressionConfig{MinSize: 8}, raw); err == nil && ok {
		f.Add(c)
	}
	f.Add([]byte{})
	f.Add([]byte{0x00})
	f.Add([]byte{0xff, 0x00, 0xaa})

	f.Fuzz(func(t *testing.T, data []byte) {
		const capBytes = 2048
		var out []byte
		var err error
		fuzztest.CheckAlloc(t, "DecompressPayload", len(data), 64, 1<<20, func() {
			out, err = DecompressPayload(data, capBytes)
		})
		if err == nil && len(out) > capBytes {
			t.Fatalf("DecompressPayload returned %d bytes > cap %d", len(out), capBytes)
		}
	})
}

func FuzzDecompressWSMessage(f *testing.F) {
	f.Add([]byte{0xf2, 0x48, 0xcd, 0xc9, 0xc9, 0x07, 0x00})
	f.Add([]byte{0x00})
	f.Add([]byte{})
	if c, ok := compressWSMessage(CompressionConfig{Enabled: true, MinSize: 8}, bytes.Repeat([]byte("ws-frame"), 64)); ok {
		f.Add(c)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		const capBytes = 2048
		var out []byte
		var err error
		fuzztest.CheckAlloc(t, "decompressWSMessage", len(data), 64, 1<<20, func() {
			out, err = decompressWSMessage(data, capBytes)
		})
		if err == nil && len(out) > capBytes {
			t.Fatalf("decompressWSMessage returned %d bytes > cap %d", len(out), capBytes)
		}
	})
}

// recordingTransport wraps a Transport and records raw sent frame payloads so tests can assert exact wire compression flags.
type recordingTransport struct {
	Transport
	mu   sync.Mutex
	sent [][]byte
}

func (r *recordingTransport) Send(to PeerID, ch Channel, payload []byte) error {
	r.mu.Lock()
	r.sent = append(r.sent, append([]byte(nil), payload...))
	r.mu.Unlock()
	return r.Transport.Send(to, ch, payload)
}

func (r *recordingTransport) lastSent() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.sent) == 0 {
		return nil
	}
	return r.sent[len(r.sent)-1]
}

func TestRelayTransportCompressionAndMixedPeers(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	clock := func() time.Time { return now }

	hub := NewLoopbackHub(LoopbackConfig{})
	srv := hub.AddPeer(1)
	rawA := &recordingTransport{Transport: hub.AddPeer(2)}
	rawB := &recordingTransport{Transport: hub.AddPeer(3)}

	// Peer A enables compression; peer B leaves it disabled (mixed compressed/uncompressed peers).
	rtA := NewRelayTransport(rawA, RelayTransportConfig{
		Now:         clock,
		Compression: CompressionConfig{Enabled: true, MinSize: 64},
	})
	rtB := NewRelayTransport(rawB, RelayTransportConfig{
		Now: clock,
	})

	forward := func() {
		for {
			pkt, ok := srv.Recv()
			if !ok {
				return
			}
			to, body, ok := decodeRelayFrame(pkt.Payload)
			if !ok || to == 0 {
				continue
			}
			_ = srv.Send(to, ChannelUnreliable, encodeRelayFrame(pkt.From, body))
		}
	}

	// Deliver membership to both peers.
	members := encodeRelayMembers(1, []PeerID{2, 3})
	_ = srv.Send(2, ChannelUnreliable, members)
	_ = srv.Send(3, ChannelUnreliable, members)
	if len(rtA.Peers()) != 1 || len(rtB.Peers()) != 1 {
		t.Fatalf("peers not populated: A=%v B=%v", rtA.Peers(), rtB.Peers())
	}

	// 1. Large compressible reliable & unreliable payloads from A -> B are compressed on the wire and inflated by B even though B has Enabled=false.
	large := bytes.Repeat([]byte("relay-snapshot-payload-"), 120)
	for _, ch := range []Channel{ChannelUnreliable, ChannelReliableOrdered} {
		if err := rtA.Send(3, ch, large); err != nil {
			t.Fatalf("rtA.Send(%v): %v", ch, err)
		}
		wireFrame := rawA.lastSent()
		_, body, ok := decodeRelayFrame(wireFrame)
		if !ok || len(body) < relayDataHeader {
			t.Fatalf("bad relay wire frame")
		}
		if (body[0] & relayBodyFlagCompressed) == 0 {
			t.Fatalf("expected compressed flag on %v relay body, got tag 0x%02x", ch, body[0])
		}
		if len(body)-relayDataHeader >= len(large) {
			t.Fatalf("compressed relay payload did not shrink: %d >= %d", len(body)-relayDataHeader, len(large))
		}
		forward()
		got, ok := rtB.Recv()
		if !ok || got.From != 2 || got.Channel != ch || !bytes.Equal(got.Payload, large) {
			t.Fatalf("rtB.Recv(%v): ok=%v from=%d ch=%v match=%v", ch, ok, got.From, got.Channel, bytes.Equal(got.Payload, large))
		}
	}

	// 2. Small and incompressible payloads from A -> B are sent uncompressed (no flag bit).
	small := []byte("small")
	if err := rtA.Send(3, ChannelUnreliable, small); err != nil {
		t.Fatalf("rtA.Send small: %v", err)
	}
	_, body, _ := decodeRelayFrame(rawA.lastSent())
	if body[0] != relayBodyUnreliable {
		t.Fatalf("small payload tag = 0x%02x, want uncompressed 0x%02x", body[0], relayBodyUnreliable)
	}
	forward()
	if got, ok := rtB.Recv(); !ok || !bytes.Equal(got.Payload, small) {
		t.Fatalf("rtB.Recv small failed: ok=%v", ok)
	}

	rng := rand.New(rand.NewPCG(7, 9))
	incomp := make([]byte, 512)
	for i := range incomp {
		incomp[i] = byte(rng.Uint32())
	}
	if err := rtA.Send(3, ChannelReliableOrdered, incomp); err != nil {
		t.Fatalf("rtA.Send incomp: %v", err)
	}
	_, body, _ = decodeRelayFrame(rawA.lastSent())
	if body[0] != relayBodyReliable {
		t.Fatalf("incompressible payload tag = 0x%02x, want uncompressed 0x%02x", body[0], relayBodyReliable)
	}
	forward()
	if got, ok := rtB.Recv(); !ok || !bytes.Equal(got.Payload, incomp) {
		t.Fatalf("rtB.Recv incomp failed: ok=%v", ok)
	}

	// 3. Uncompressed peer B -> compressed peer A works seamlessly.
	if err := rtB.Send(2, ChannelReliableOrdered, large); err != nil {
		t.Fatalf("rtB.Send: %v", err)
	}
	_, bodyB, _ := decodeRelayFrame(rawB.lastSent())
	if bodyB[0] != relayBodyReliable {
		t.Fatalf("uncompressed peer B sent tag 0x%02x, want 0x%02x", bodyB[0], relayBodyReliable)
	}
	forward()
	if got, ok := rtA.Recv(); !ok || !bytes.Equal(got.Payload, large) {
		t.Fatalf("rtA.Recv from B failed: ok=%v", ok)
	}

	// 4. Out-of-order compressed reliable frames preserve the compressed flag through ooo buffering.
	comp1, ok1, err1 := CompressPayload(CompressionConfig{MinSize: 8}, bytes.Repeat([]byte("ooo-one-"), 40))
	comp2, ok2, err2 := CompressPayload(CompressionConfig{MinSize: 8}, bytes.Repeat([]byte("ooo-two-"), 40))
	if err1 != nil || !ok1 || err2 != nil || !ok2 {
		t.Fatalf("compress ooo test data failed")
	}
	// rtB has received reliable seq 1 and seq 2 from peer 2; send seq 4 before seq 3!
	_ = srv.Send(3, ChannelUnreliable, encodeRelayFrame(2, encodeRelayData(relayBodyReliable|relayBodyFlagCompressed, 4, comp2)))
	if _, ok := rtB.Recv(); ok {
		t.Fatalf("expected seq 4 to wait behind missing seq 3")
	}
	_ = srv.Send(3, ChannelUnreliable, encodeRelayFrame(2, encodeRelayData(relayBodyReliable|relayBodyFlagCompressed, 3, comp1)))
	p3, ok3 := rtB.Recv()
	p4, ok4 := rtB.Recv()
	if !ok3 || !ok4 || !bytes.Equal(p3.Payload, bytes.Repeat([]byte("ooo-one-"), 40)) || !bytes.Equal(p4.Payload, bytes.Repeat([]byte("ooo-two-"), 40)) {
		t.Fatalf("OOO compressed relay delivery mismatch: ok3=%v ok4=%v", ok3, ok4)
	}

	// 5. Decompression bomb & malformed frames on RelayTransport are refused and counted in InboxStats without wedging the stream.
	if err := rtB.SetCompression(CompressionConfig{MaxInflated: 512}); err != nil {
		t.Fatalf("rtB.SetCompression: %v", err)
	}
	bomb, _, _ := CompressPayload(CompressionConfig{MinSize: 8}, make([]byte, 32768))
	// Unreliable bomb + malformed.
	_ = srv.Send(3, ChannelUnreliable, encodeRelayFrame(2, encodeRelayData(relayBodyUnreliable|relayBodyFlagCompressed, 99, bomb)))
	_ = srv.Send(3, ChannelUnreliable, encodeRelayFrame(2, encodeRelayData(relayBodyUnreliable|relayBodyFlagCompressed, 100, []byte{0xff, 0x00})))
	// Reliable bomb at seq 5, followed by valid seq 6.
	_ = srv.Send(3, ChannelUnreliable, encodeRelayFrame(2, encodeRelayData(relayBodyReliable|relayBodyFlagCompressed, 5, bomb)))
	_ = srv.Send(3, ChannelUnreliable, encodeRelayFrame(2, encodeRelayData(relayBodyReliable, 6, []byte("after-bomb"))))

	pktAfter, ok := rtB.Recv()
	if !ok || string(pktAfter.Payload) != "after-bomb" || pktAfter.Seq != 6 {
		t.Fatalf("expected valid reliable seq 6 after bomb, got ok=%v seq=%d payload=%q", ok, pktAfter.Seq, pktAfter.Payload)
	}
	if got := rtB.InboxStats().DecompressionRefused; got != 3 {
		t.Fatalf("DecompressionRefused = %d, want 3", got)
	}
}

func buildSampleWorldSnapshot(tb testing.TB) []byte {
	tb.Helper()
	hub := NewLoopbackHub(LoopbackConfig{})
	srvT := hub.AddPeer(1)
	cliT := hub.AddPeer(2)
	sw := NewServerWorld(srvT)
	for i := range 64 {
		props := make([]byte, 24)
		binary.BigEndian.PutUint32(props[0:4], uint32(i%4))
		binary.BigEndian.PutUint32(props[4:8], 100)
		sw.Spawn(EntityState{
			ComponentState: ComponentState{
				Kind:  uint16(1 + i%4),
				X:     float32(i) * 16.0,
				Y:     float32(i%8) * 16.0,
				VX:    1.5,
				VY:    0,
				Props: props,
			},
		})
	}
	if err := sw.Step(1); err != nil {
		tb.Fatal(err)
	}
	var snapshot []byte
	for {
		pkt, ok := cliT.Recv()
		if !ok {
			break
		}
		if len(pkt.Payload) > len(snapshot) {
			snapshot = pkt.Payload
		}
	}
	if len(snapshot) == 0 {
		tb.Fatal("expected non-empty snapshot")
	}
	return snapshot
}

func TestNetplaySnapshotCompressionRatio(t *testing.T) {
	snapshot := buildSampleWorldSnapshot(t)
	c1, ok1 := compressForTransport(CompressionConfig{Enabled: true, MinSize: DefaultCompressionMinSize, Level: flate.BestSpeed}, snapshot)
	cDef, okDef := compressForTransport(CompressionConfig{Enabled: true, MinSize: DefaultCompressionMinSize}, snapshot)
	if !ok1 || !okDef {
		t.Fatalf("expected 64-entity snapshot (%d bytes) to compress: ok1=%v okDef=%v", len(snapshot), ok1, okDef)
	}
	if len(c1)*3 > len(snapshot) || len(cDef)*3 > len(snapshot) {
		t.Fatalf("expected >=3x compression ratio on 64-entity snapshot: raw=%d lvl1=%d def=%d", len(snapshot), len(c1), len(cDef))
	}
	t.Logf("64-entity snapshot: raw=%d bytes, level1=%d bytes (%.2fx), default=%d bytes (%.2fx)",
		len(snapshot), len(c1), float64(len(snapshot))/float64(len(c1)), len(cDef), float64(len(snapshot))/float64(len(cDef)))
}

func BenchmarkNetplaySnapshotCompression(b *testing.B) {
	snapshot := buildSampleWorldSnapshot(b)

	b.Run("RawPassThrough", func(b *testing.B) {
		b.ReportMetric(float64(len(snapshot)), "wire_bytes/pkt")
		for b.Loop() {
			cp := append([]byte(nil), snapshot...)
			if len(cp) != len(snapshot) {
				b.Fatal("unexpected len")
			}
		}
	})

	for _, tc := range []struct {
		name  string
		level int
	}{
		{name: "DeflateLevel1", level: flate.BestSpeed},
		{name: "DeflateDefault", level: 0},
	} {
		b.Run(tc.name, func(b *testing.B) {
			cfg := CompressionConfig{Enabled: true, MinSize: DefaultCompressionMinSize, Level: tc.level}
			comp, ok := compressForTransport(cfg, snapshot)
			if !ok {
				b.Fatalf("expected snapshot (%d bytes) to compress", len(snapshot))
			}
			b.ReportMetric(float64(len(comp)), "wire_bytes/pkt")
			b.ReportMetric(float64(len(snapshot))/float64(len(comp)), "ratio")
			b.ResetTimer()
			for b.Loop() {
				c, ok := compressForTransport(cfg, snapshot)
				if !ok {
					b.Fatal("compress failed")
				}
				out, err := DecompressPayload(c, maxUDPPayloadSize)
				if err != nil || len(out) != len(snapshot) {
					b.Fatalf("decompress failed: %v", err)
				}
			}
		})
	}
}
