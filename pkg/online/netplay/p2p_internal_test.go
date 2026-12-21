package netplay

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/binary"
	"testing"
)

func TestP2PProbeWaitSetFIFORingEviction(t *testing.T) {
	var ws p2pProbeWaitSet
	const total = p2pProbeWaitCap + 44 // 300 entries > 256 cap
	ids := make([]p2pProbeTxID, total)
	for i := range total {
		binary.BigEndian.PutUint64(ids[i][:], uint64(i+1))
		ws.add(ids[i], int64(1000+i))
	}
	// Oldest 44 entries must be evicted; all 256 most recent entries must still match.
	for i := range 44 {
		if _, ok := ws.match(ids[i]); ok {
			t.Fatalf("evicted txID %d unexpectedly matched", i)
		}
	}
	for i := 44; i < total; i++ {
		ts, ok := ws.match(ids[i])
		if !ok || ts != int64(1000+i) {
			t.Fatalf("recent txID %d = (%d, %v), want (%d, true)", i, ts, ok, 1000+i)
		}
	}
}

func TestDeriveP2PKeysBindsSessionAndOrderedPubKeys(t *testing.T) {
	privA, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey A: %v", err)
	}
	privB, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey B: %v", err)
	}

	keysA, err := deriveP2PKeys(privA, privB.PublicKey(), 1, 2, "match-1", []byte("tok"))
	if err != nil {
		t.Fatalf("deriveP2PKeys A: %v", err)
	}
	keysB, err := deriveP2PKeys(privB, privA.PublicKey(), 2, 1, "match-1", []byte("tok"))
	if err != nil {
		t.Fatalf("deriveP2PKeys B: %v", err)
	}
	if keysA.probeKey != keysB.probeKey {
		t.Fatal("probeKey mismatch between A and B")
	}
	if keysA.sendKey != keysB.recvKey || keysA.recvKey != keysB.sendKey {
		t.Fatal("directional AEAD key mismatch between A and B")
	}
	if keysA.sendKey == keysA.recvKey {
		t.Fatal("sendKey must differ from recvKey")
	}

	// Changing session ID must produce distinct keys even with identical X25519 keys and token.
	keysOtherSession, err := deriveP2PKeys(privA, privB.PublicKey(), 1, 2, "match-2", []byte("tok"))
	if err != nil {
		t.Fatalf("deriveP2PKeys other session: %v", err)
	}
	if keysOtherSession.probeKey == keysA.probeKey || keysOtherSession.sendKey == keysA.sendKey {
		t.Fatal("distinct Session values produced identical derived keys")
	}
}
