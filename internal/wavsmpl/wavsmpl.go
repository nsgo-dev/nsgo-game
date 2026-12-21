// Package wavsmpl reads and writes the loop of a RIFF/WAVE sampler (smpl) chunk. The asset converter (pkg/tooling/audioconv) writes and reads it at build time and the music player (pkg/sound) reads it at run time, so both agree on which loop a file carries.
package wavsmpl

import (
	"encoding/binary"
	"math"
)

// HeaderSize and LoopSize are the sizes of a smpl chunk's fixed fields and of each loop record in it.
const (
	HeaderSize = 36
	LoopSize   = 24
)

// MaxSize is the largest smpl chunk body whose loops are read: loop points are optional metadata, so a chunk too large to be a sampler chunk with a few loops is skipped, as an unknown chunk is.
const MaxSize = HeaderSize + 64*LoopSize

// Loop is a region of a sound in sample frames, from Start up to, but not including, End.
type Loop struct {
	Start, End int
}

// Within reports whether l is a non-empty region inside a sound of frames frames. A reader drops a loop that is not, which another tool may have written, rather than refusing audio that plays.
func (l Loop) Within(frames int) bool {
	return l.Start >= 0 && l.Start < l.End && l.End <= frames
}

// Chunk returns a smpl chunk, header included, holding l as its one forward loop that repeats forever. A smpl chunk's loop end is the last frame played, so it is l.End-1.
func Chunk(sampleRate int, l Loop) []byte {
	chunk := make([]byte, 8+HeaderSize+LoopSize)
	copy(chunk[0:4], "smpl")
	binary.LittleEndian.PutUint32(chunk[4:8], HeaderSize+LoopSize)
	b := chunk[8:]
	// Manufacturer and product are 0: no particular sampler.
	binary.LittleEndian.PutUint32(b[8:12], uint32(1_000_000_000/sampleRate)) // sample period in nanoseconds
	binary.LittleEndian.PutUint32(b[12:16], 60)                              // MIDI unity note: middle C, played at the recorded pitch
	binary.LittleEndian.PutUint32(b[28:32], 1)                               // one loop
	r := b[HeaderSize:]
	// Cue point ID 0, type 0 (forward), fraction 0 and play count 0 (forever) stay zero.
	binary.LittleEndian.PutUint32(r[8:12], uint32(l.Start))
	binary.LittleEndian.PutUint32(r[12:16], uint32(l.End-1))
	return chunk
}

// Parse returns the first forward loop of a smpl chunk's body, with its end made exclusive, or false when it holds none.
func Parse(body []byte) (Loop, bool) {
	if len(body) < HeaderSize {
		return Loop{}, false
	}
	n := binary.LittleEndian.Uint32(body[28:32])
	for i := uint64(0); i < uint64(n); i++ {
		off := HeaderSize + i*LoopSize
		if off+LoopSize > uint64(len(body)) {
			break
		}
		r := body[off : off+LoopSize]
		if binary.LittleEndian.Uint32(r[4:8]) != 0 {
			continue
		}
		start := int64(binary.LittleEndian.Uint32(r[8:12]))
		end := int64(binary.LittleEndian.Uint32(r[12:16])) + 1
		if start > math.MaxInt32 || end > math.MaxInt32 {
			return Loop{}, false
		}
		return Loop{Start: int(start), End: int(end)}, true
	}
	return Loop{}, false
}
