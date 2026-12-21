package wavsmpl

import (
	"encoding/binary"
	"testing"
)

func TestChunkParseRoundTrip(t *testing.T) {
	chunk := Chunk(48000, Loop{Start: 100, End: 300})
	if string(chunk[0:4]) != "smpl" || binary.LittleEndian.Uint32(chunk[4:8]) != HeaderSize+LoopSize {
		t.Fatalf("chunk header = %q %d, want smpl %d", chunk[0:4], binary.LittleEndian.Uint32(chunk[4:8]), HeaderSize+LoopSize)
	}
	if got := binary.LittleEndian.Uint32(chunk[8+HeaderSize+12:]); got != 299 {
		t.Fatalf("written loop end = %d, want 299, the last frame played", got)
	}
	l, ok := Parse(chunk[8:])
	if !ok || l != (Loop{Start: 100, End: 300}) {
		t.Fatalf("Parse = %+v, %v; want {100 300}, true", l, ok)
	}
}

// body returns a smpl chunk body declaring n loops and holding the given loop records, each a type, a start and an inclusive end.
func body(n uint32, loops ...[3]uint32) []byte {
	b := make([]byte, HeaderSize+len(loops)*LoopSize)
	binary.LittleEndian.PutUint32(b[28:32], n)
	for i, l := range loops {
		r := b[HeaderSize+i*LoopSize:]
		binary.LittleEndian.PutUint32(r[4:8], l[0])
		binary.LittleEndian.PutUint32(r[8:12], l[1])
		binary.LittleEndian.PutUint32(r[12:16], l[2])
	}
	return b
}

func TestParse(t *testing.T) {
	tests := []struct {
		name string
		body []byte
		want Loop
		ok   bool
	}{
		{"short header", make([]byte, HeaderSize-1), Loop{}, false},
		{"no loops", body(0), Loop{}, false},
		{"first forward loop after a ping-pong one", body(2, [3]uint32{1, 5, 9}, [3]uint32{0, 10, 19}), Loop{Start: 10, End: 20}, true},
		{"count past the body", body(1000, [3]uint32{0, 0, 3}), Loop{Start: 0, End: 4}, true},
		{"record missing", body(1), Loop{}, false},
		{"frame beyond int32", body(1, [3]uint32{0, 0, 0xFFFFFFFF}), Loop{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Parse(tt.body)
			if got != tt.want || ok != tt.ok {
				t.Fatalf("Parse = %+v, %v; want %+v, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestLoopWithin(t *testing.T) {
	tests := []struct {
		loop Loop
		want bool
	}{
		{Loop{Start: 0, End: 10}, true},
		{Loop{Start: 9, End: 10}, true},
		{Loop{Start: 5, End: 5}, false},
		{Loop{Start: -1, End: 5}, false},
		{Loop{Start: 0, End: 11}, false},
	}
	for _, tt := range tests {
		if got := tt.loop.Within(10); got != tt.want {
			t.Errorf("%+v.Within(10) = %v, want %v", tt.loop, got, tt.want)
		}
	}
}
