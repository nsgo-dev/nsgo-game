package oggvorbis

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// streamPacket is a packet with the granule position and end-of-stream flag the page completing it carried.
type streamPacket struct {
	data    []byte
	granule int64
	eos     bool
}

// splitPackets returns the packets of the first Vorbis stream in data.
func splitPackets(t testing.TB, data []byte) []streamPacket {
	t.Helper()
	pr := newPacketReader(bytes.NewReader(data))
	var out []streamPacket
	for {
		pk, err := pr.next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, streamPacket{data: slices.Clone(pk.data), granule: pk.granule, eos: pk.eos})
		if pk.eos {
			return out
		}
	}
}

// pageWriter lays packets out in Ogg pages of at most segs lacing values each, the way an encoder would, so tests can reshape a stream.
type pageWriter struct {
	serial uint32
	seq    uint32
	segs   int
	pages  [][]byte
}

func (w *pageWriter) page(flags byte, granule int64, lacing, body []byte) {
	p := make([]byte, pageHeaderSize, pageHeaderSize+len(lacing)+len(body))
	copy(p, "OggS")
	p[5] = flags
	binary.LittleEndian.PutUint64(p[6:], uint64(granule))
	binary.LittleEndian.PutUint32(p[14:], w.serial)
	binary.LittleEndian.PutUint32(p[18:], w.seq)
	p[26] = byte(len(lacing))
	p = append(p, lacing...)
	p = append(p, body...)
	binary.LittleEndian.PutUint32(p[22:], crcUpdate(0, p))
	w.pages = append(w.pages, p)
	w.seq++
}

// write pages packets, ending a page after each one that carries a granule position or ends the stream and whenever a page has segs lacing values, so a long packet continues on the next page.
func (w *pageWriter) write(packets []streamPacket) {
	var lacing, body []byte
	flags := byte(pageBOS)
	flush := func(granule int64, eos, continues bool) {
		f := flags
		if eos {
			f |= pageEOS
		}
		w.page(f, granule, lacing, body)
		lacing, body, flags = nil, nil, 0
		if continues {
			flags = pageContinued
		}
	}
	for _, pk := range packets {
		data := pk.data
		for started := false; ; started = true {
			if len(lacing) == w.segs {
				flush(-1, false, started)
			}
			n := min(len(data), 255)
			lacing = append(lacing, byte(n))
			body = append(body, data[:n]...)
			data = data[n:]
			if n < 255 {
				break
			}
		}
		if pk.granule >= 0 || pk.eos {
			flush(pk.granule, pk.eos, false)
		}
	}
	if len(lacing) > 0 {
		flush(-1, true, false)
	}
}

func (w *pageWriter) bytes() []byte { return bytes.Join(w.pages, nil) }

func readVector(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(vectorDir(t), name+".ogg"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func decodeAll(t testing.TB, data []byte) []float32 {
	t.Helper()
	got, _, _, err := DecodeAll(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeAll: %v", err)
	}
	return got
}

func TestRepagedStreamDecodesTheSame(t *testing.T) {
	data := readVector(t, "stereo-44100-q10")
	want := decodeAll(t, data)
	for _, segs := range []int{1, 2, 7, 255} {
		w := pageWriter{serial: 7, segs: segs}
		w.write(splitPackets(t, data))
		if got := decodeAll(t, w.bytes()); !slices.Equal(got, want) {
			t.Errorf("pages of %d segments decode to %d samples that differ from the original's %d", segs, len(got), len(want))
		}
	}
}

func TestMultiplexedStreamDecodesOnlyVorbis(t *testing.T) {
	data := readVector(t, "mono-16000")
	want := decodeAll(t, data)
	vorbis := pageWriter{serial: 1, segs: 4}
	vorbis.write(splitPackets(t, data))
	other := pageWriter{serial: 2, segs: 4}
	other.write([]streamPacket{
		{data: []byte("\x80theora-not-vorbis"), granule: 0},
		{data: bytes.Repeat([]byte{0xa5}, 2000), granule: 10},
		{data: bytes.Repeat([]byte{0x5a}, 300), granule: 20, eos: true},
	})
	// Beginning pages come first, then the two streams' pages interleave.
	pages := [][]byte{other.pages[0], vorbis.pages[0]}
	rest := [][]byte{}
	for i := 1; i < max(len(vorbis.pages), len(other.pages)); i++ {
		if i < len(other.pages) {
			rest = append(rest, other.pages[i])
		}
		if i < len(vorbis.pages) {
			rest = append(rest, vorbis.pages[i])
		}
	}
	mux := bytes.Join(append(pages, rest...), nil)
	if got := decodeAll(t, mux); !slices.Equal(got, want) {
		t.Fatalf("the multiplexed file decodes to %d samples that differ from the Vorbis stream's %d", len(got), len(want))
	}
}

func TestChainedStreams(t *testing.T) {
	a := readVector(t, "stereo-22050")
	wantA := decodeAll(t, a)
	got := decodeAll(t, bytes.Join([][]byte{a, a, a}, nil))
	if want := slices.Concat(wantA, wantA, wantA); !slices.Equal(got, want) {
		t.Fatalf("three chained copies decode to %d samples, want the %d of three decodes", len(got), len(want))
	}
	_, _, _, err := DecodeAll(bytes.NewReader(slices.Concat(a, readVector(t, "mono-16000"))))
	if !errors.Is(err, ErrFormatChange) {
		t.Fatalf("a chain from stereo 22050 Hz to mono 16000 Hz returned %v, want ErrFormatChange", err)
	}
}

func TestDamagedStreams(t *testing.T) {
	data := readVector(t, "stereo-32000")
	want := decodeAll(t, data)
	w := pageWriter{serial: 3, segs: 3}
	w.write(splitPackets(t, data))
	if len(w.pages) < 8 {
		t.Fatalf("only %d pages to damage", len(w.pages))
	}
	mid := len(w.pages) / 2

	t.Run("garbage before the first page", func(t *testing.T) {
		got := decodeAll(t, slices.Concat([]byte("RIFF....OggXOg"), bytes.Repeat([]byte{0}, 5000), w.bytes()))
		if !slices.Equal(got, want) {
			t.Fatalf("decoded %d samples that differ from the clean stream's %d", len(got), len(want))
		}
	})
	for _, tc := range []struct {
		name   string
		damage func(pages [][]byte) [][]byte
	}{
		{"lost page", func(p [][]byte) [][]byte { return slices.Delete(p, mid, mid+1) }},
		{"corrupt page", func(p [][]byte) [][]byte {
			bad := slices.Clone(p[mid])
			bad[len(bad)-1] ^= 0xff
			p[mid] = bad
			return p
		}},
		{"garbage between pages", func(p [][]byte) [][]byte { return slices.Insert(p, mid, []byte("OggS\x00garbage that is no page")) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pages := tc.damage(slices.Clone(w.pages))
			got, _, ch, err := DecodeAll(bytes.NewReader(bytes.Join(pages, nil)))
			if err != nil {
				t.Fatalf("DecodeAll: %v", err)
			}
			if len(got) == 0 || len(got) > len(want) {
				t.Fatalf("decoded %d samples around the damage, want some and at most the clean %d", len(got), len(want))
			}
			// The audio before the damage decodes as in the clean stream.
			if n := 2000 * ch; !slices.Equal(got[:n], want[:n]) {
				t.Fatal("the start of the stream differs from the clean decode")
			}
		})
	}
	t.Run("cut inside a page", func(t *testing.T) {
		full := w.bytes()
		got, _, _, err := DecodeAll(bytes.NewReader(full[:len(full)-100]))
		if err != io.ErrUnexpectedEOF {
			t.Fatalf("DecodeAll returned %v, want io.ErrUnexpectedEOF", err)
		}
		if len(got) == 0 || !slices.Equal(got, want[:len(got)]) {
			t.Fatalf("decoded %d samples before the cut that differ from the clean stream", len(got))
		}
	})
}

func TestNotVorbis(t *testing.T) {
	for name, data := range map[string][]byte{
		"empty": nil,
		"wav":   []byte("RIFF\x24\x00\x00\x00WAVEfmt "),
		"opus page": func() []byte {
			w := pageWriter{segs: 255}
			w.write([]streamPacket{{data: []byte("OpusHead\x01\x02"), granule: 0, eos: true}})
			return w.bytes()
		}(),
	} {
		if _, err := NewReader(bytes.NewReader(data)); err == nil {
			t.Errorf("%s: NewReader accepted it", name)
		}
	}
}

func TestReaderHoldsBoundedPCM(t *testing.T) {
	a := readVector(t, "stereo-48000-qlow")
	long := bytes.Repeat(a, 40)
	rd, err := NewReader(bytes.NewReader(long))
	if err != nil {
		t.Fatal(err)
	}
	dst := make([]float32, 300*rd.Channels())
	total, maxBuf, maxHeld := 0, 0, 0
	for {
		n, err := rd.Read(dst)
		total += n
		maxBuf = max(maxBuf, cap(rd.buf))
		maxHeld = max(maxHeld, cap(rd.heldData))
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if want := 40 * len(decodeAll(t, a)); total != want {
		t.Fatalf("read %d samples, want %d", total, want)
	}
	// A packet completes at most a long block's half, 2048 frames here; the buffer grows by doubling, so it may reach twice that.
	if limit := rd.dec.blocksize[1] * rd.Channels(); maxBuf > limit {
		t.Fatalf("the reader held up to %d samples of PCM for a %d-sample stream, more than %d", maxBuf, total, limit)
	}
	// Reading ahead to each stream's first granule position keeps about a page of compressed packets, and a page holds at most 65307 bytes.
	if limit := 2 * 65307; maxHeld > limit {
		t.Fatalf("the reader read ahead up to %d compressed bytes, more than %d", maxHeld, limit)
	}
}

func TestStereoDownmix(t *testing.T) {
	// Vorbis 5.1: front left, center, front right, rear left, rear right, LFE.
	src := []float32{1, 0, 0, 0, 0, 1, 0, 1, 0, 0, 0, 0, 1, 1, 1, 1, 1, 1}
	dst := make([]float32, 6)
	if n := Stereo(dst, src, 6); n != 6 {
		t.Fatalf("Stereo wrote %d samples, want 6", n)
	}
	if dst[1] != 0 || !(dst[0] > 0) {
		t.Errorf("front left alone mixes to %v, want left only", dst[:2])
	}
	if dst[2] != dst[3] || !(dst[2] > 0) {
		t.Errorf("center alone mixes to %v, want both sides equally", dst[2:4])
	}
	if d := dst[4] - 1; !(d <= 1e-6) || !(d >= -1e-6) || dst[4] != dst[5] {
		t.Errorf("every channel at full scale mixes to %v, want 1 on both sides", dst[4:6])
	}
	mono := make([]float32, 4)
	if n := Stereo(mono, []float32{0.25, -0.5}, 1); n != 4 || !slices.Equal(mono, []float32{0.25, 0.25, -0.5, -0.5}) {
		t.Errorf("mono to stereo gave %v (%d)", mono, n)
	}
}

func FuzzDecode(f *testing.F) {
	if _, err := os.Stat(filepath.Join("testdata", "go.mod")); err == nil {
		for _, name := range []string{"mono-8000", "mono-11025-q0", "stereo-48000-qlow"} {
			data, err := os.ReadFile(filepath.Join("testdata", name+".ogg"))
			if err != nil {
				f.Fatal(err)
			}
			f.Add(data)
		}
	}
	f.Add([]byte("OggS"))
	f.Fuzz(func(t *testing.T, data []byte) {
		rd, err := NewReader(bytes.NewReader(data))
		if err != nil {
			return
		}
		dst := make([]float32, 1024*rd.Channels())
		// Each packet a fuzzed stream holds completes at most a long block, so the bytes bound the output and a runaway loop shows as a failure.
		limit := (len(data) + 1) * 8192 * rd.Channels()
		for total := 0; ; {
			n, err := rd.Read(dst)
			total += n
			for _, v := range dst[:n] {
				if v != v || !(v <= 1) || !(v >= -1) {
					t.Fatalf("sample %v outside [-1, 1]", v)
				}
			}
			if err != nil {
				return
			}
			if total > limit {
				t.Fatalf("decoded %d samples from %d bytes", total, len(data))
			}
		}
	})
}
