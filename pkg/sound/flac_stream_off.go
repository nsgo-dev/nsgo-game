//go:build nsgo_noflac

package sound

import (
	"fmt"
	"io"

	"github.com/nsgo-dev/nsgo/audio"
)

const flacLinked = false

// errNoFLAC reports a FLAC source in a build without the FLAC decoder. It wraps audio.NotSupported, so the mixer hands the source to the platform decoder.
var errNoFLAC = &StreamError{Format: "flac", Op: "open", Err: fmt.Errorf("%w: built with nsgo_noflac (%w)", ErrUnsupportedFormat, audio.NotSupported)}

// FLACStream stands in for the FLAC decoder, which nsgo_noflac leaves out of this build. NewFLACStream never returns one.
type FLACStream struct{ AudioStream }

// NewFLACStream returns an error wrapping ErrUnsupportedFormat and audio.NotSupported: this build has no FLAC decoder.
func NewFLACStream(io.Reader) (*FLACStream, error) { return nil, errNoFLAC }

// DecodeFLAC returns an error wrapping ErrUnsupportedFormat and audio.NotSupported: this build has no FLAC decoder.
func DecodeFLAC([]byte) (PCM, error) { return PCM{}, errNoFLAC }
