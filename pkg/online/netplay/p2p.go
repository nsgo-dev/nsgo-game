package netplay

import (
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
)

// P2PPath reports which network path an established P2P or WebRTC transport is using.
type P2PPath uint8

const (
	// PathUnknown indicates that connection establishment has not yet completed or failed.
	PathUnknown P2PPath = iota
	// PathDirect indicates a direct peer-to-peer connection (NAT hole-punched UDP or WebRTC DataChannel).
	PathDirect
	// PathRelay indicates that direct traversal failed or was unavailable and traffic is flowing through RelayFallback.
	PathRelay
)

// String returns a human-readable path name.
func (p P2PPath) String() string {
	switch p {
	case PathDirect:
		return "direct"
	case PathRelay:
		return "relay"
	default:
		return "unknown"
	}
}

var (
	// ErrHolePunchFailed reports that simultaneous UDP NAT hole-punching could not establish a direct path before PunchTimeout and no RelayFallback was configured.
	ErrHolePunchFailed = errors.New("net: UDP NAT hole-punching failed")
	// ErrP2PUnavailable reports that native UDP P2P hole-punching is unavailable on this build target (such as js/wasm, where WebRTCTransport or RelayFallback should be used).
	ErrP2PUnavailable = errors.New("net: UDP P2P hole-punching unavailable on this target")
)

const (
	// p2pProbeReq..p2pProbeNominateAck are distinct from STUN (top two bits 00), Noise handshake (0xA1..0xA4), and sealed UDP datagrams (0xB1..0xC1) so all three protocols demultiplex unambiguously on one UDP socket.
	p2pProbeReq         byte = 0xD0
	p2pProbeResp        byte = 0xD1
	p2pProbeNominate    byte = 0xD2
	p2pProbeNominateAck byte = 0xD3

	p2pProbeHeaderSize = 1 + 4 + 4 + 8 // type(1) + from(4) + to(4) + txID(8)
	p2pProbeMACSize    = sha256.Size   // 32
	p2pProbeSize       = p2pProbeHeaderSize + p2pProbeMACSize

	p2pProbeWaitCap        = 256
	maxP2PRemoteCandidates = 64
	maxP2PEarlyDatagrams   = 64
)

type p2pProbeTxID [8]byte

func newP2PProbeTxID() p2pProbeTxID {
	var id p2pProbeTxID
	_, _ = rand.Read(id[:])
	return id
}

// p2pSessionKeys holds the derived probe MAC key and directional ChaCha20-Poly1305 keys for one P2P link.
type p2pSessionKeys struct {
	probeKey [32]byte
	sendKey  [32]byte
	recvKey  [32]byte
	sendDir  uint32
	recvDir  uint32
}

// deriveP2PKeys computes forward-secret directional AEAD keys and a connectivity-probe HMAC key from an X25519 shared secret, ordered ephemeral public keys, session identifier, optional application SessionToken, and the ordered pair of PeerIDs.
func deriveP2PKeys(localPriv *ecdh.PrivateKey, remotePub *ecdh.PublicKey, localID, remoteID PeerID, session string, sessionToken []byte) (p2pSessionKeys, error) {
	if err := validateX25519PrivateKey(localPriv); err != nil {
		return p2pSessionKeys{}, err
	}
	if err := validateX25519PublicKey(remotePub); err != nil {
		return p2pSessionKeys{}, err
	}
	if localID == 0 || remoteID == 0 || localID == remoteID {
		return p2pSessionKeys{}, ErrInvalidPacket
	}
	shared, err := localPriv.ECDH(remotePub)
	if err != nil {
		return p2pSessionKeys{}, fmt.Errorf("%w: %w", ErrInvalidKey, err)
	}
	defer clear(shared)

	localPubBytes := localPriv.PublicKey().Bytes()
	remotePubBytes := remotePub.Bytes()
	lowID, highID := localID, remoteID
	pubLow, pubHigh := localPubBytes, remotePubBytes
	if lowID > highID {
		lowID, highID = highID, lowID
		pubLow, pubHigh = remotePubBytes, localPubBytes
	}
	var ids [8]byte
	binary.BigEndian.PutUint32(ids[0:4], uint32(lowID))
	binary.BigEndian.PutUint32(ids[4:8], uint32(highID))

	derive := func(label string) [32]byte {
		h := sha256.New()
		h.Write([]byte(label))
		h.Write([]byte{0})
		h.Write(ids[:])
		h.Write(pubLow)
		h.Write(pubHigh)
		h.Write(shared)
		var lenBuf [4]byte
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(session)))
		h.Write(lenBuf[:])
		h.Write([]byte(session))
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(sessionToken)))
		h.Write(lenBuf[:])
		h.Write(sessionToken)
		var out [32]byte
		copy(out[:], h.Sum(nil))
		return out
	}

	probeKey := derive("nsgo-netplay-p2p-probe-v1")
	lowToHigh := derive("nsgo-netplay-p2p-l2h-v1")
	highToLow := derive("nsgo-netplay-p2p-h2l-v1")

	if localID < remoteID {
		return p2pSessionKeys{
			probeKey: probeKey,
			sendKey:  lowToHigh,
			recvKey:  highToLow,
			sendDir:  udpDirClientToServer,
			recvDir:  udpDirServerToClient,
		}, nil
	}
	return p2pSessionKeys{
		probeKey: probeKey,
		sendKey:  highToLow,
		recvKey:  lowToHigh,
		sendDir:  udpDirServerToClient,
		recvDir:  udpDirClientToServer,
	}, nil
}

func encodeP2PPubKeyToken(pub *ecdh.PublicKey) string {
	return base64.RawURLEncoding.EncodeToString(pub.Bytes())
}

func decodeP2PPubKeyToken(token string) (*ecdh.PublicKey, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		return nil, ErrInvalidKey
	}
	pub, err := ecdh.X25519().NewPublicKey(raw)
	if err != nil {
		return nil, ErrInvalidKey
	}
	return pub, nil
}

// encodeP2PProbe encodes an HMAC-SHA256 authenticated ICE-lite connectivity probe or nomination message.
func encodeP2PProbe(typ byte, from, to PeerID, txID p2pProbeTxID, probeKey [32]byte) []byte {
	b := make([]byte, p2pProbeSize)
	b[0] = typ
	binary.BigEndian.PutUint32(b[1:5], uint32(from))
	binary.BigEndian.PutUint32(b[5:9], uint32(to))
	copy(b[9:17], txID[:])
	mac := hmac.New(sha256.New, probeKey[:])
	mac.Write(b[:p2pProbeHeaderSize])
	copy(b[p2pProbeHeaderSize:], mac.Sum(nil))
	return b
}

// decodeP2PProbe validates the size, type, and HMAC-SHA256 tag of an incoming connectivity probe or nomination message.
func decodeP2PProbe(b []byte, probeKey [32]byte) (typ byte, from, to PeerID, txID p2pProbeTxID, ok bool) {
	if len(b) != p2pProbeSize {
		return 0, 0, 0, p2pProbeTxID{}, false
	}
	typ = b[0]
	switch typ {
	case p2pProbeReq, p2pProbeResp, p2pProbeNominate, p2pProbeNominateAck:
	default:
		return 0, 0, 0, p2pProbeTxID{}, false
	}
	mac := hmac.New(sha256.New, probeKey[:])
	mac.Write(b[:p2pProbeHeaderSize])
	expected := mac.Sum(nil)
	if !hmac.Equal(b[p2pProbeHeaderSize:], expected) {
		return 0, 0, 0, p2pProbeTxID{}, false
	}
	from = PeerID(binary.BigEndian.Uint32(b[1:5]))
	to = PeerID(binary.BigEndian.Uint32(b[5:9]))
	copy(txID[:], b[9:17])
	return typ, from, to, txID, true
}

// p2pProbeWaitSet tracks up to p2pProbeWaitCap outstanding probe transaction IDs in a bounded FIFO ring buffer so adding entry 257 evicts only the single oldest entry rather than wiping in-flight probes.
type p2pProbeWaitSet struct {
	mu    sync.Mutex
	sent  map[p2pProbeTxID]int64 // unix nanos when sent
	ring  [p2pProbeWaitCap]p2pProbeTxID
	head  int
	count int
}

func (w *p2pProbeWaitSet) add(id p2pProbeTxID, nowNano int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.sent == nil {
		w.sent = make(map[p2pProbeTxID]int64, p2pProbeWaitCap)
	}
	if _, exists := w.sent[id]; exists {
		w.sent[id] = nowNano
		return
	}
	if w.count == p2pProbeWaitCap {
		oldest := w.ring[w.head]
		delete(w.sent, oldest)
		w.ring[w.head] = id
		w.head = (w.head + 1) % p2pProbeWaitCap
	} else {
		tail := (w.head + w.count) % p2pProbeWaitCap
		w.ring[tail] = id
		w.count++
	}
	w.sent[id] = nowNano
}

func (w *p2pProbeWaitSet) match(id p2pProbeTxID) (int64, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	t, ok := w.sent[id]
	if ok {
		delete(w.sent, id)
	}
	return t, ok
}
