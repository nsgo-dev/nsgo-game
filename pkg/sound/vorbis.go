//go:build !nsgo_novorbis

package sound

import (
	"io"

	"github.com/nsgo-dev/nsgo-game/internal/oggvorbis"
)

// vorbisLinked reports whether this build has the Ogg Vorbis decoder, which the nsgo_novorbis tag leaves out.
const vorbisLinked = true

type vorbisReader = oggvorbis.Reader

func newVorbisReader(r io.Reader) (*vorbisReader, error) { return oggvorbis.NewReader(r) }

func decodeVorbis(r io.Reader) (samples []float32, sampleRate, channels int, err error) {
	return oggvorbis.DecodeAll(r)
}

// foldVorbis folds interleaved samples in Vorbis channel order to stereo in dst and returns the stereo sample count.
func foldVorbis(dst, src []float32, channels int) int { return oggvorbis.Stereo(dst, src, channels) }
