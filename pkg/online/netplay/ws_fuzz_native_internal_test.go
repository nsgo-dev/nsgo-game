//go:build !js

package netplay

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
)

func FuzzReadWSFrame(f *testing.F) {
	// Valid unmasked and masked binary frames.
	var unmasked bytes.Buffer
	_ = writeWSFrame(&unmasked, wsOpBinary, false, []byte("hello"))
	f.Add(unmasked.Bytes())

	var masked bytes.Buffer
	_ = writeWSFrame(&masked, wsOpBinary, true, []byte("masked-payload"))
	f.Add(masked.Bytes())

	// Valid control frames (ping, pong, close).
	var ping bytes.Buffer
	_ = writeWSFrame(&ping, wsOpPing, true, []byte("ping"))
	f.Add(ping.Bytes())

	// Slow-loris header declaring a 4 MiB payload with no payload bytes behind it.
	var bigHdr [10]byte
	bigHdr[0] = 0x80 | wsOpBinary
	bigHdr[1] = 127
	binary.BigEndian.PutUint64(bigHdr[2:10], maxWSMessageSize)
	f.Add(bigHdr[:])

	// Empty and truncated headers.
	f.Add([]byte{})
	f.Add([]byte{0x82})

	f.Fuzz(func(t *testing.T, data []byte) {
		var (
			fin     bool
			op      byte
			payload []byte
			isMask  bool
			err     error
		)
		fuzztest.CheckAlloc(t, "readWSFrame", len(data), 32, 4<<20, func() {
			fin, op, payload, isMask, err = readWSFrame(bufio.NewReader(bytes.NewReader(data)))
		})
		if err != nil {
			return
		}
		if uint64(len(payload)) > uint64(len(data)) {
			t.Fatalf("readWSFrame returned payload len %d > input len %d", len(payload), len(data))
		}
		if op >= wsOpClose && (!fin || len(payload) > 125 || op > wsOpPong) {
			t.Fatalf("readWSFrame accepted invalid control frame: fin=%v op=0x%x len=%d masked=%v", fin, op, len(payload), isMask)
		}
		// Valid unfragmented frames within limit must re-encode and read back cleanly.
		if fin && op <= wsOpPong {
			var out bytes.Buffer
			if err := writeWSFrame(&out, op, isMask, payload); err != nil {
				t.Fatalf("writeWSFrame of read frame failed: %v", err)
			}
			fin2, op2, payload2, mask2, err := readWSFrame(bufio.NewReader(bytes.NewReader(out.Bytes())))
			if err != nil {
				t.Fatalf("re-reading written WS frame failed: %v", err)
			}
			if fin2 != fin || op2 != op || mask2 != isMask || !bytes.Equal(payload2, payload) {
				t.Fatalf("WS frame round-trip mismatch")
			}
		}
	})
}
