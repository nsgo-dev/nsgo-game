package editor

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
)

func TestTrackIdentityKeepsSameTargetTracksDistinct(t *testing.T) {
	tracks := []cutscene.Track{
		{Kind: cutscene.TrackAnimation, Target: "hero"},
		{Kind: cutscene.TrackAnimation, Target: "hero"},
		{Kind: cutscene.TrackAim, Target: "hero"},
		{Kind: cutscene.TrackAnimation, Target: "villain"},
		{Kind: cutscene.TrackAnimation, ID: "named", Target: "hero"},
		{Kind: cutscene.TrackAnimation, Target: "hero"},
		{Kind: cutscene.TrackStretch, Object: "rope"},
		{Kind: cutscene.TrackStretch, Object: "rope"},
	}
	want := []string{"animation:hero", "animation:hero:1", "aim:hero", "animation:villain", "id:named", "animation:hero:2", "stretch:rope", "stretch:rope:1"}
	seen := map[string]int{}
	for i := range tracks {
		got := trackIdentity(tracks, i)
		if got != want[i] {
			t.Errorf("trackIdentity(%d) = %q, want %q", i, got, want[i])
		}
		if j, dup := seen[got]; dup {
			t.Errorf("tracks %d and %d share identity %q", j, i, got)
		}
		seen[got] = i
	}
}
