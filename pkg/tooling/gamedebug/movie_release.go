//go:build release

package gamedebug

import (
	"context"
	"errors"
	"image"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo/core"
)

// Environment variables used by `game dev -movie` in development builds.
const (
	MovieDirEnv    = "NSGO_GAME_MOVIE_DIR"
	MovieFPSEnv    = "NSGO_GAME_MOVIE_FPS"
	MovieFramesEnv = "NSGO_GAME_MOVIE_FRAMES"
	MovieReplayEnv = "NSGO_GAME_MOVIE_REPLAY"
)

// MovieManifestVersion is the movie.yaml schema version.
const MovieManifestVersion = 1

const (
	// MovieAudioVideoOnly indicates a video-only movie recording.
	MovieAudioVideoOnly = "video-only"
	// MovieAudioWAVFile is the audio file written alongside a movie sequence.
	MovieAudioWAVFile = "audio.wav"
)

// MovieSize records the pixel dimensions of captured movie frames in movie.yaml.
type MovieSize struct {
	Width  int `yaml:"width"`
	Height int `yaml:"height"`
}

// MovieManifest describes a movie.yaml manifest in development builds.
type MovieManifest struct {
	Version         int       `yaml:"version"`
	FPS             int       `yaml:"fps"`
	Rate            int       `yaml:"rate"`
	Frames          int       `yaml:"frames"`
	Steps           int       `yaml:"steps"`
	Size            MovieSize `yaml:"size"`
	Seed            uint64    `yaml:"seed"`
	Replay          string    `yaml:"replay,omitempty"`
	Audio           string    `yaml:"audio"`
	AudioSampleRate int       `yaml:"audioSampleRate,omitempty"`
	AudioChannels   int       `yaml:"audioChannels,omitempty"`
}

// MovieOptions configures fixed-rate deterministic movie capture in development builds.
type MovieOptions struct {
	Dir             string
	FPS             int
	Frames          int
	Capture         func(ctx context.Context) (*image.RGBA, error)
	BeforeCapture   func() error
	Target          *core.Ref
	Seed            uint64
	Replay          string
	Audio           func(dst []float32) error
	AudioSampleRate int
	AudioChannels   int
	OnFrame         func(frame int)
	OnDone          func(MovieManifest, error)
}

// MovieStatus describes the progress of a MovieSession in development builds.
type MovieStatus struct {
	Active bool
	Frames int
	Steps  int
	Dir    string
	FPS    int
	Rate   int
	Audio  string
}

// MovieSession is a no-op stub in release builds.
type MovieSession struct{}

var errMovieReleaseUnavailable = errors.New("gamedebug: movie capture is unavailable in release builds")

// RecordMovie reports that movie capture is unavailable in release builds.
func RecordMovie(*core.Scope, *gameloop.Loop, MovieOptions) (func() error, error) {
	return nil, errMovieReleaseUnavailable
}

// StartMovie reports that movie capture is unavailable in release builds.
func StartMovie(*core.Scope, *gameloop.Loop, MovieOptions) (*MovieSession, error) {
	return nil, errMovieReleaseUnavailable
}

// Done returns a closed channel in release builds.
func (*MovieSession) Done() <-chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

// Wait reports that movie capture is unavailable in release builds.
func (*MovieSession) Wait() (MovieManifest, error) {
	return MovieManifest{}, errMovieReleaseUnavailable
}

// Status returns the zero status in release builds.
func (*MovieSession) Status() MovieStatus { return MovieStatus{} }

// Stop is a no-op in release builds.
func (*MovieSession) Stop() (MovieManifest, error) { return MovieManifest{}, nil }

// DevMovieOptions always returns false in release builds.
func DevMovieOptions() (MovieOptions, bool, error) { return MovieOptions{}, false, nil }

// EncodeMovieManifest reports that movie capture is unavailable in release builds.
func EncodeMovieManifest(MovieManifest) ([]byte, error) {
	return nil, errMovieReleaseUnavailable
}

// ParseMovieManifest reports that movie capture is unavailable in release builds.
func ParseMovieManifest([]byte) (MovieManifest, error) {
	return MovieManifest{}, errMovieReleaseUnavailable
}

// LoadMovieManifest reports that movie capture is unavailable in release builds.
func LoadMovieManifest(string) (MovieManifest, error) {
	return MovieManifest{}, errMovieReleaseUnavailable
}
