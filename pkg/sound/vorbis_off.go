//go:build nsgo_novorbis

package sound

import (
	"fmt"
	"io"

	"github.com/nsgo-dev/nsgo/audio"
)

const vorbisLinked = false

// errNoVorbis reports an Ogg Vorbis source in a build without the decoder. It wraps audio.NotSupported, so the mixer hands the source to the platform decoder.
var errNoVorbis = fmt.Errorf("%w: built with nsgo_novorbis (%w)", ErrUnsupportedFormat, audio.NotSupported)

// vorbisReader stands in for the Ogg Vorbis decoder, which nsgo_novorbis leaves out of this build. newVorbisReader never returns one.
type vorbisReader struct{}

func (*vorbisReader) SampleRate() int             { return 0 }
func (*vorbisReader) Channels() int               { return 0 }
func (*vorbisReader) Read([]float32) (int, error) { return 0, errNoVorbis }

func newVorbisReader(io.Reader) (*vorbisReader, error) { return nil, errNoVorbis }

func decodeVorbis(io.Reader) ([]float32, int, int, error) { return nil, 0, 0, errNoVorbis }

func foldVorbis([]float32, []float32, int) int { return 0 }
