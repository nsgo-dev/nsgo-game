package sound

import (
	"encoding/binary"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/wavsmpl"
	"github.com/nsgo-dev/nsgo/audio"
)

// WAVLoop returns the loop authored into src's WAV file: the first forward loop of its first smpl chunk that has one, such as the chunk game assets writes from an import target's loop, from start up to, but not including, end. It reads src.Data only, so ok is false for a source given by URI, and also for one that is not WAV, carries no forward loop, or has a loop that does not lie inside its audio.
//
// The times are rounded up to the nanosecond, so turning them back into sample frames in integer arithmetic, by truncating or by rounding, gives the authored frames; in floating point a frame's time can multiply out just below the frame, so round there, as the software mixer does. Pass start to PlayLooped, or let PlayAuthoredLoop read it.
func WAVLoop(src audio.Source) (start, end time.Duration, ok bool) {
	w, ok := scanWAVLoop(src.Data)
	if !ok {
		return 0, 0, false
	}
	return frameTime(w.loop.Start, w.rate), frameTime(w.loop.End, w.rate), true
}

// PlayAuthoredLoop plays src as PlayLooped does, with the loop authored into its WAV file (WAVLoop), or recorded for it in the asset manifest (AuthoredLoop), instead of a loop start given in code: the first pass plays from the start and every later pass repeats the loop forever, fading in over fade as any previous music fades out.
//
// A loop that ends before the file does is honoured on every backend by playing src without the frames after the loop end, which a loop that repeats forever never reaches; the music group's effect chain, if any, is applied after that. A recorded loop plays as PlayLoopedRange plays it. A src with neither loop, including a WAV given by URI rather than Data, loops the whole track, as PlayLooped with a loopStart of 0 does. If src is empty, PlayAuthoredLoop stops the music over fade.
func (mu *Music) PlayAuthoredLoop(src audio.Source, fade time.Duration) {
	if sourceEmpty(src) {
		mu.Stop(fade)
		return
	}
	w, ok := scanWAVLoop(src.Data)
	if !ok {
		start, end, _ := recordedLoop(src)
		mu.playSingle(src, true, start, end, fade)
		return
	}
	if w.loop.End < w.frames {
		src = audio.Source{Data: w.truncate(src.Data, w.loop.End)}
	}
	mu.playSingle(src, true, frameTime(w.loop.Start, w.rate), 0, fade)
}

// wavLoopInfo is what scanWAVLoop reads from an in-memory RIFF/WAVE file.
type wavLoopInfo struct {
	rate       int
	frameBytes int
	// dataHeader is the offset of the data chunk's header and frames the whole frames its body holds.
	dataHeader int
	frames     int
	loop       wavsmpl.Loop
}

// scanWAVLoop walks the chunks of wav and returns its sample rate, data chunk and authored loop, or false when wav is not a RIFF/WAVE file with a fmt chunk, a data chunk that fits in it, and a forward loop inside its audio. It follows audioconv.DecodeWAV through the shared wavsmpl rules: only the first smpl chunk holding a forward loop counts, and one larger than wavsmpl.MaxSize is skipped.
func scanWAVLoop(wav []byte) (wavLoopInfo, bool) {
	if len(wav) < 12 || string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return wavLoopInfo{}, false
	}
	var (
		w        wavLoopInfo
		hasFmt   bool
		hasData  bool
		hasLoop  bool
		dataSize int
	)
	for off := 12; off+8 <= len(wav); {
		id := string(wav[off : off+4])
		size := binary.LittleEndian.Uint32(wav[off+4 : off+8])
		body := off + 8
		if uint64(size) > uint64(len(wav)-body) {
			// A chunk running past the end of the bytes leaves the data's length unknown.
			return wavLoopInfo{}, false
		}
		chunk := wav[body : body+int(size)]
		switch id {
		case "fmt ":
			if len(chunk) < 16 {
				return wavLoopInfo{}, false
			}
			channels := int(binary.LittleEndian.Uint16(chunk[2:4]))
			bits := int(binary.LittleEndian.Uint16(chunk[14:16]))
			w.rate = int(binary.LittleEndian.Uint32(chunk[4:8]))
			if channels <= 0 || w.rate <= 0 || bits <= 0 || bits%8 != 0 {
				return wavLoopInfo{}, false
			}
			w.frameBytes = channels * bits / 8
			hasFmt = true
		case "data":
			// The last data chunk is the audio, as for the runtime decoders and audioconv.DecodeWAV, so the loop is checked against, and truncate cuts, the frames that play.
			w.dataHeader, dataSize = off, len(chunk)
			hasData = true
		case "smpl":
			if !hasLoop && len(chunk) <= wavsmpl.MaxSize {
				w.loop, hasLoop = wavsmpl.Parse(chunk)
			}
		}
		off = body + int(size) + int(size&1)
	}
	if !hasFmt || !hasData || !hasLoop {
		return wavLoopInfo{}, false
	}
	w.frames = dataSize / w.frameBytes
	if !w.loop.Within(w.frames) {
		return wavLoopInfo{}, false
	}
	return w, true
}

// truncate returns a copy of wav, the file w was read from, whose data chunk holds only its first frames frames; every other chunk is kept as it is.
func (w wavLoopInfo) truncate(wav []byte, frames int) []byte {
	body := w.dataHeader + 8
	oldSize := int(binary.LittleEndian.Uint32(wav[w.dataHeader+4 : body]))
	after := min(body+oldSize+oldSize&1, len(wav))
	newSize := frames * w.frameBytes
	out := make([]byte, 0, body+newSize+1+len(wav)-after)
	out = append(out, wav[:body]...)
	out = append(out, wav[body:body+newSize]...)
	if newSize&1 == 1 {
		out = append(out, 0)
	}
	out = append(out, wav[after:]...)
	binary.LittleEndian.PutUint32(out[w.dataHeader+4:body], uint32(newSize))
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out
}

// frameTime returns the time at which frame starts in audio played at rate frames a second, rounded up to the nanosecond.
func frameTime(frame, rate int) time.Duration {
	n := int64(frame) * int64(time.Second)
	r := int64(rate)
	return time.Duration((n + r - 1) / r)
}
