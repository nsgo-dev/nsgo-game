package sound

import (
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
)

// dataKey identifies the bytes of an audio.Source by where they are, so looking a source up reads none of them.
type dataKey struct {
	first *byte
	n     int
}

// authoredLoops holds the loops RegisterAuthoredLoop recorded.
var authoredLoops struct {
	mu     sync.RWMutex
	byURI  map[string]loopRegion
	byData map[dataKey]loopRegion
}

// RegisterAuthoredLoop records the loop authored into the sound at uri, from start up to end in the decoded audio, for AuthoredLoop, Music.PlayAuthoredLoop and InteractiveMusic. The asset manifest game assets generates calls it for every looping sound converted to AAC or MP3, whose files carry no loop points, so a game rarely needs to. src is the sound as the game plays it: its bytes when they are embedded, which are then recognised as long as they are passed on without being copied. A loop with a negative start or an end not after its start is ignored.
func RegisterAuthoredLoop(uri string, src audio.Source, start, end time.Duration) {
	if start < 0 || end <= start {
		return
	}
	r := loopRegion{start: start, end: end}
	l := &authoredLoops
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.byURI == nil {
		l.byURI, l.byData = map[string]loopRegion{}, map[dataKey]loopRegion{}
	}
	for _, u := range []string{uri, src.URI} {
		if u != "" {
			l.byURI[u] = r
		}
	}
	if len(src.Data) > 0 {
		l.byData[dataKey{&src.Data[0], len(src.Data)}] = r
	}
}

// AuthoredLoop returns the loop the asset manifest recorded for the sound at path, an "asset:" URI or the path after "asset:", from start up to, but not including, end. The times are positions in the decoded audio. ok is false for a sound without a recorded loop, which includes every WAV: its loop is in the file, where WAVLoop reads it.
func AuthoredLoop(path string) (start, end time.Duration, ok bool) {
	l := &authoredLoops
	l.mu.RLock()
	defer l.mu.RUnlock()
	r, ok := l.byURI[path]
	if !ok && !strings.HasPrefix(path, "asset:") {
		r, ok = l.byURI["asset:"+path]
	}
	return r.start, r.end, ok
}

// recordedLoop returns the loop RegisterAuthoredLoop recorded for src.
func recordedLoop(src audio.Source) (start, end time.Duration, ok bool) {
	if len(src.Data) == 0 {
		return AuthoredLoop(src.URI)
	}
	l := &authoredLoops
	l.mu.RLock()
	defer l.mu.RUnlock()
	r, ok := l.byData[dataKey{&src.Data[0], len(src.Data)}]
	return r.start, r.end, ok
}
