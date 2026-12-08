package netplay

import (
	"encoding/binary"
	"testing"
)

type benchSim struct {
	state [32]uint64
	buf   [256]byte
}

func (s *benchSim) Step(inputs []InputFrame) {
	for _, in := range inputs {
		idx := int(in.Peer) & 31
		s.state[idx] = s.state[idx]*6364136223846793005 + in.Bits + uint64(in.Tick) + uint64(uint16(in.Axes[0]))
	}
}

func (s *benchSim) Save() []byte {
	for i, v := range s.state {
		binary.LittleEndian.PutUint64(s.buf[i*8:(i+1)*8], v)
	}
	return s.buf[:]
}

func (s *benchSim) Load(snapshot []byte) error {
	for i := range s.state {
		s.state[i] = binary.LittleEndian.Uint64(snapshot[i*8 : (i+1)*8])
	}
	return nil
}

func (s *benchSim) Checksum() uint64 {
	var h uint64 = 14695981039346656037
	for _, v := range s.state {
		h ^= v
		h *= 1099511628211
	}
	return h
}

// benchTransport is a zero-allocation ring-buffered Transport for benchmarking
// RollbackSession without measuring transport heap allocations.
type benchTransport struct {
	id    PeerID
	peers []PeerID
	inbox [64]Packet
	head  int
	tail  int
	count int
}

func (t *benchTransport) push(from PeerID, payload []byte) {
	if t.count == len(t.inbox) {
		return
	}
	t.inbox[t.tail] = Packet{From: from, Channel: ChannelReliableOrdered, Payload: payload}
	t.tail = (t.tail + 1) & (len(t.inbox) - 1)
	t.count++
}

func (t *benchTransport) Send(PeerID, Channel, []byte) error { return nil }

func (t *benchTransport) Recv() (Packet, bool) {
	if t.count == 0 {
		return Packet{}, false
	}
	p := t.inbox[t.head]
	t.head = (t.head + 1) & (len(t.inbox) - 1)
	t.count--
	return p, true
}

func (t *benchTransport) LocalID() PeerID { return t.id }
func (t *benchTransport) Peers() []PeerID { return t.peers }
func (t *benchTransport) Close() error    { return nil }

func writeSingleInputBuf(dst []byte, in InputFrame) []byte {
	dst = dst[:0]
	dst = append(dst, syncMsgInputSingle)
	return appendInputFrame(dst, in)
}

func BenchmarkRollbackStepSteadyState(b *testing.B) {
	tr := &benchTransport{id: 1, peers: []PeerID{2}}
	sim := &benchSim{}
	s := NewRollbackSession(RollbackConfig{
		Transport:        tr,
		Sim:              sim,
		Peers:            []PeerID{1, 2},
		MaxRollback:      8,
		InputDelay:       2,
		ChecksumInterval: 60,
	})
	var pktBuf [32]byte
	// Warm up past initial retention / pruning window.
	for i := range uint32(320) {
		in2 := InputFrame{Tick: i + 2, Peer: 2, Bits: uint64(i & 7)}
		tr.push(2, writeSingleInputBuf(pktBuf[:0], in2))
		if err := s.Step(InputFrame{Bits: uint64(i & 15)}); err != nil {
			b.Fatal(err)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t := s.Tick()
		in2 := InputFrame{Tick: t + 2, Peer: 2, Bits: uint64(t & 7)}
		tr.push(2, writeSingleInputBuf(pktBuf[:0], in2))
		if err := s.Step(InputFrame{Bits: uint64(t & 15)}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRollbackStepResim4(b *testing.B) {
	tr := &benchTransport{id: 1, peers: []PeerID{2}}
	sim := &benchSim{}
	s := NewRollbackSession(RollbackConfig{
		Transport:        tr,
		Sim:              sim,
		Peers:            []PeerID{1, 2},
		MaxRollback:      8,
		InputDelay:       0,
		ChecksumInterval: 60,
	})
	var pktBuf [32]byte
	// Warm up 320 ticks with 4-tick delayed remote inputs that always differ from prediction.
	for i := range uint32(320) {
		if i >= 4 {
			lateTick := i - 4
			in2 := InputFrame{Tick: lateTick, Peer: 2, Bits: uint64(lateTick + 1)}
			tr.push(2, writeSingleInputBuf(pktBuf[:0], in2))
		}
		if err := s.Step(InputFrame{Bits: uint64(i & 15)}); err != nil {
			b.Fatal(err)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t := s.Tick()
		lateTick := t - 4
		in2 := InputFrame{Tick: lateTick, Peer: 2, Bits: uint64(lateTick + 1)}
		tr.push(2, writeSingleInputBuf(pktBuf[:0], in2))
		if err := s.Step(InputFrame{Bits: uint64(t & 15)}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRollbackStep4PeersSteadyState(b *testing.B) {
	tr := &benchTransport{id: 1, peers: []PeerID{2, 3, 4}}
	sim := &benchSim{}
	s := NewRollbackSession(RollbackConfig{
		Transport:        tr,
		Sim:              sim,
		Peers:            []PeerID{1, 2, 3, 4},
		MaxRollback:      8,
		InputDelay:       2,
		ChecksumInterval: 60,
	})
	var pktBufs [3][32]byte
	for i := range uint32(320) {
		for p := range 3 {
			pid := PeerID(p + 2)
			in := InputFrame{Tick: i + 2, Peer: pid, Bits: uint64((i + uint32(p)) & 7)}
			tr.push(pid, writeSingleInputBuf(pktBufs[p][:0], in))
		}
		if err := s.Step(InputFrame{Bits: uint64(i & 15)}); err != nil {
			b.Fatal(err)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t := s.Tick()
		for p := range 3 {
			pid := PeerID(p + 2)
			in := InputFrame{Tick: t + 2, Peer: pid, Bits: uint64((t + uint32(p)) & 7)}
			tr.push(pid, writeSingleInputBuf(pktBufs[p][:0], in))
		}
		if err := s.Step(InputFrame{Bits: uint64(t & 15)}); err != nil {
			b.Fatal(err)
		}
	}
}
