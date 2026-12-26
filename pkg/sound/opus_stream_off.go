//go:build nsgo_noopus

package sound

import (
	"fmt"
	"io"

	"github.com/nsgo-dev/nsgo/audio"
)

const opusLinked = false

// errNoOpus reports an Ogg Opus source in a build without the Ogg Opus decoder. It wraps audio.NotSupported, so the mixer hands the source to the platform decoder.
var errNoOpus = &StreamError{Format: "opus", Op: "open", Err: fmt.Errorf("%w: built with nsgo_noopus (%w)", ErrUnsupportedFormat, audio.NotSupported)}

// OpusStream stands in for the Ogg Opus decoder, which nsgo_noopus leaves out of this build. NewOpusStream never returns one.
type OpusStream struct{ AudioStream }

// NewOpusStream returns an error wrapping ErrUnsupportedFormat and audio.NotSupported: this build has no Ogg Opus decoder.
func NewOpusStream(io.Reader) (*OpusStream, error) { return nil, errNoOpus }

// DecodeOpus returns an error wrapping ErrUnsupportedFormat and audio.NotSupported: this build has no Ogg Opus decoder.
func DecodeOpus([]byte) (PCM, error) { return PCM{}, errNoOpus }
