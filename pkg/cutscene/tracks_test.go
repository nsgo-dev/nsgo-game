package cutscene_test

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/game/pkg/cutscene"
	"github.com/nsgo-dev/game/pkg/l10n"
	"github.com/nsgo-dev/game/pkg/loaderr"
	"github.com/nsgo-dev/game/pkg/particles"
	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func makeSceneForTracks() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:     "knight",
					X:      10,
					Y:      20,
					Sprite: &sceneformat.SpriteRef{Atlas: "hero", Frame: "idle_0"},
					Components: map[string]any{
						"glow": map[string]any{"intensity": float64(0.25)},
					},
				},
				{
					ID:    "gate",
					X:     100,
					Y:     50,
					Alpha: f32Ptr(1),
				},
				{
					ID:    "ghost",
					X:     200,
					Y:     80,
					Alpha: f32Ptr(0),
				},
			},
		}},
	}
}

func TestAnimationTrackAdditiveBlend(t *testing.T) {
	doc := makeSceneForTracks()
	anim := &resource.Animation{
		Header: resource.Header{Version: resource.CurrentVersion, Type: resource.KindAnimation},
		Length: 1,
		Tracks: []resource.Track{
			{Property: "x", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 4}}},
			{Property: "y", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 2}}},
			{Property: "scaleX", Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 1, Value: 1.5}}},
		},
	}
	data, err := resource.Encode(anim)
	if err != nil {
		t.Fatal(err)
	}
	base := &resource.Animation{
		Header: resource.Header{Version: resource.CurrentVersion, Type: resource.KindAnimation},
		Length: 1,
		Tracks: []resource.Track{{Property: "x", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 10}}}},
	}
	baseData, err := resource.Encode(base)
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{"anims/add.yaml": {Data: data}, "anims/base.yaml": {Data: baseData}}
	c := cutscene.Cutscene{Version: 2, Kind: cutscene.KindTimeline, Length: cutscene.Duration(time.Second), Tracks: []cutscene.Track{
		{Kind: cutscene.TrackAnimation, Target: "knight", Clips: []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(time.Second), Animation: "anims/base.yaml", Hold: true}}},
		{Kind: cutscene.TrackAnimation, Target: "knight", Clips: []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(time.Second), Animation: "anims/add.yaml", Blend: cutscene.BlendAdd}}},
	}}
	tp, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc, FS: fsys})
	if err != nil {
		t.Fatal(err)
	}
	tp.Seek(500 * time.Millisecond)
	knight := &doc.Layers[0].Objects[0]
	if math.Abs(float64(knight.X-7)) > 1e-4 || math.Abs(float64(knight.Y-21)) > 1e-4 {
		t.Fatalf("additive pose x=%v y=%v, want 7, 21", knight.X, knight.Y)
	}
	if got := knight.EffectiveScaleX(); math.Abs(float64(got-1.25)) > 1e-4 {
		t.Fatalf("additive scaleX=%v, want 1.25", got)
	}
}

func TestAnimationTrackAdditiveRejectsDiscreteKeys(t *testing.T) {
	doc := makeSceneForTracks()
	anim := &resource.Animation{
		Header: resource.Header{Version: resource.CurrentVersion, Type: resource.KindAnimation},
		Length: 1,
		Tracks: []resource.Track{{Property: "sprite.frame", Frames: []resource.FrameKey{{Time: 0, Frame: "idle"}}}},
	}
	data, err := resource.Encode(anim)
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{"anims/frame.yaml": {Data: data}}
	c := cutscene.Cutscene{Version: 2, Kind: cutscene.KindTimeline, Length: cutscene.Duration(time.Second), Tracks: []cutscene.Track{{Kind: cutscene.TrackAnimation, Target: "knight", Clips: []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(time.Second), Animation: "anims/frame.yaml", Blend: cutscene.BlendAdd}}}}}
	_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc, FS: fsys})
	if err == nil || !strings.Contains(err.Error(), "discrete") {
		t.Fatalf("NewTimelinePlayer error = %v, want additive discrete blend error", err)
	}
}

func TestSignalMarkersRoundTripAndValidation(t *testing.T) {
	raw := `# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
length: 6s
tracks:
  - id: sig
    name: Signals
    kind: signal
    markers:
      - id: m1
        at: 1.5s
        name: gate_open
        args:
          a: true
          item10: 10
          item2: 2
          z: north
        onSkip: fire
      - id: m2
        at: 4.2s
        name: give_key
`
	c, err := cutscene.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	encoded, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode failed: %v", err)
	}
	// Keys must be in strict lexicographical order: a, item10, item2, z.
	idxA := bytes.Index(encoded, []byte("a: true"))
	idx10 := bytes.Index(encoded, []byte("item10: 10"))
	idx2 := bytes.Index(encoded, []byte("item2: 2"))
	idxZ := bytes.Index(encoded, []byte("z: north"))
	if !(idxA > 0 && idxA < idx10 && idx10 < idx2 && idx2 < idxZ) {
		t.Fatalf("args keys not sorted lexicographically:\n%s", encoded)
	}
	c2, err := cutscene.Parse(encoded)
	if err != nil {
		t.Fatalf("re-Parse failed: %v", err)
	}
	encoded2, err := cutscene.Encode(c2)
	if err != nil {
		t.Fatalf("re-Encode failed: %v", err)
	}
	if !bytes.Equal(encoded, encoded2) {
		t.Fatalf("non-idempotent round trip:\n--- first ---\n%s\n--- second ---\n%s", encoded, encoded2)
	}

	// Validation errors.
	badCases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "clips on signal track",
			yaml: "version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: signal\n    clips:\n      - start: 0s\n        duration: 1s\n",
			want: "markers, not clips",
		},
		{
			name: "markers on actor track",
			yaml: "version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: actor\n    target: knight\n    markers:\n      - at: 1s\n        name: ping\n",
			want: "only valid on signal tracks",
		},
		{
			name: "unordered markers",
			yaml: "version: 2\nkind: timeline\nlength: 5s\ntracks:\n  - kind: signal\n    markers:\n      - at: 3s\n        name: b\n      - at: 1s\n        name: a\n",
			want: "earlier than previous marker",
		},
		{
			name: "marker past length",
			yaml: "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: signal\n    markers:\n      - at: 3s\n        name: late\n",
			want: "extends past cutscene length",
		},
		{
			name: "invalid onSkip",
			yaml: "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: signal\n    markers:\n      - at: 1s\n        name: late\n        onSkip: maybe\n",
			want: "unknown onSkip",
		},
		{
			name: "non-scalar marker arg",
			yaml: "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: signal\n    markers:\n      - at: 1s\n        name: bad\n        args:\n          list: [1, 2]\n",
			want: "must be a scalar",
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := cutscene.Parse([]byte(tc.yaml)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse err = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestSignalMarkersRuntimeSeekSkipStopAndPlayerSkip(t *testing.T) {
	c := cutscene.Cutscene{
		Version:   2,
		Kind:      cutscene.KindTimeline,
		Length:    cutscene.Duration(5 * time.Second),
		Skippable: true,
		Tracks: []cutscene.Track{
			{
				ID:   "sig1",
				Kind: cutscene.TrackSignal,
				Markers: []cutscene.Marker{
					{At: cutscene.Duration(0), Name: "start_cue"},
					{At: cutscene.Duration(2 * time.Second), Name: "mid_ignore", Args: map[string]any{"k": "v"}},
					{At: cutscene.Duration(3 * time.Second), Name: "gate_open", Args: map[string]any{"gate": "north"}, OnSkip: cutscene.SkipFire},
					{At: cutscene.Duration(5 * time.Second), Name: "end_cue", OnSkip: cutscene.SkipFire},
				},
			},
			{
				ID:   "sig2",
				Kind: cutscene.TrackSignal,
				Markers: []cutscene.Marker{
					{At: cutscene.Duration(1 * time.Second), Name: "early_cue", OnSkip: cutscene.SkipFire},
					{At: cutscene.Duration(2 * time.Second), Name: "mid_second"},
				},
			},
		},
	}

	type sigEvent struct {
		name string
		args map[string]any
	}
	var got []sigEvent
	tp, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		OnSignal: func(name string, args map[string]any) {
			got = append(got, sigEvent{name: name, args: args})
			if args != nil {
				args["mutated"] = true // must not affect cutscene definition
			}
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	// Seek must NEVER fire signals.
	tp.Seek(4 * time.Second)
	tp.Seek(0)
	if len(got) != 0 {
		t.Fatalf("Seek fired signals: %+v", got)
	}

	// Play and step across all markers in one shot -> strict chronological order across both tracks.
	tp.Play()
	tp.Update(2500 * time.Millisecond)
	wantHalf := []string{"start_cue", "early_cue", "mid_ignore", "mid_second"}
	var gotNames []string
	for _, ev := range got {
		gotNames = append(gotNames, ev.name)
	}
	if !slices.Equal(gotNames, wantHalf) {
		t.Fatalf("Update(2.5s) signals = %v, want %v", gotNames, wantHalf)
	}
	// Stepping further without crossing new markers does not refire.
	tp.Update(200 * time.Millisecond)
	if len(got) != 4 {
		t.Fatalf("unexpected refire: %+v", got)
	}
	// Skip fires ONLY unfired markers with onSkip: fire (gate_open, end_cue), NOT early_cue (already fired).
	if !tp.Skip() {
		t.Fatal("Skip returned false")
	}
	gotNames = nil
	for _, ev := range got {
		gotNames = append(gotNames, ev.name)
	}
	wantAll := []string{"start_cue", "early_cue", "mid_ignore", "mid_second", "gate_open", "end_cue"}
	if !slices.Equal(gotNames, wantAll) {
		t.Fatalf("after Skip signals = %v, want %v", gotNames, wantAll)
	}

	// Reset and verify args were not mutated and Stop does NOT fire onSkip: fire markers.
	got = nil
	tp.Reset()
	tp.Play()
	tp.Update(500 * time.Millisecond)
	if len(got) != 1 || got[0].name != "start_cue" {
		t.Fatalf("after Reset + Update(0.5s) = %+v", got)
	}
	if !tp.Stop() {
		t.Fatal("Stop returned false")
	}
	if len(got) != 1 {
		t.Fatalf("Stop fired onSkip markers: %+v", got)
	}

	// Verify Player.Skip() also triggers onSkip: fire markers.
	got = nil
	var pl *cutscene.Player
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		pl = cutscene.NewPlayer(cx, cutscene.Options{})
		return core.View{Class: "flex-1", Children: []core.Node{pl.View()}}
	})
	if _, err := pl.PlayTimeline(c, cutscene.TimelineTarget{
		OnSignal: func(name string, args map[string]any) {
			got = append(got, sigEvent{name: name, args: args})
		},
	}, nil); err != nil {
		t.Fatalf("PlayTimeline: %v", err)
	}
	app.Settle()
	pl.Step(1500 * time.Millisecond)
	if !pl.Skip() {
		t.Fatal("Player.Skip returned false")
	}
	app.Settle()
	gotNames = nil
	for _, ev := range got {
		gotNames = append(gotNames, ev.name)
	}
	// At 1.5s: start_cue and early_cue fired during Step; Skip fires gate_open and end_cue (skipping mid_ignore & mid_second).
	wantPlayerSkip := []string{"start_cue", "early_cue", "gate_open", "end_cue"}
	if !slices.Equal(gotNames, wantPlayerSkip) {
		t.Fatalf("Player.Skip signals = %v, want %v", gotNames, wantPlayerSkip)
	}
	// Original args must remain clean.
	if _, mutated := c.Tracks[0].Markers[1].Args["mutated"]; mutated {
		t.Fatal("marker args mutated by callback")
	}
}

func TestActivationTrackWithScrubbing(t *testing.T) {
	doc := makeSceneForTracks()
	c := cutscene.Cutscene{
		Version: 2,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(6 * time.Second),
		Tracks: []cutscene.Track{
			{
				ID:     "act-gate",
				Kind:   cutscene.TrackActivation,
				Target: "gate",
				Clips: []cutscene.Clip{
					{Start: cutscene.Duration(1 * time.Second), Duration: cutscene.Duration(2 * time.Second)},
					{Start: cutscene.Duration(4 * time.Second), Duration: cutscene.Duration(2 * time.Second)},
				},
			},
			{
				ID:     "act-ghost",
				Kind:   cutscene.TrackActivation,
				Target: "ghost",
				Clips: []cutscene.Clip{
					{Start: cutscene.Duration(2 * time.Second), Duration: cutscene.Duration(2 * time.Second)},
				},
			},
		},
	}

	var events []string
	tp, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Doc: doc,
		OnActivation: func(target string, active bool) {
			events = append(events, fmt.Sprintf("%s=%v", target, active))
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	gate := &doc.Layers[0].Objects[1]
	ghost := &doc.Layers[0].Objects[2]

	// t=0: both inactive.
	tp.Seek(0)
	if gate.EffectiveAlpha() != 0 || ghost.EffectiveAlpha() != 0 {
		t.Fatalf("t=0 alphas gate=%v ghost=%v, want 0, 0", gate.EffectiveAlpha(), ghost.EffectiveAlpha())
	}
	if active, ok := tp.ObjectActive("gate"); !ok || active {
		t.Fatalf("t=0 ObjectActive(gate) = %v, %v", active, ok)
	}

	// t=1.5s: gate visible (1), ghost hidden (0).
	tp.Seek(1500 * time.Millisecond)
	if gate.EffectiveAlpha() != 1 || ghost.EffectiveAlpha() != 0 {
		t.Fatalf("t=1.5s alphas gate=%v ghost=%v, want 1, 0", gate.EffectiveAlpha(), ghost.EffectiveAlpha())
	}

	// t=2.5s: both visible (ghost was initially alpha:0, becomes 1 during activation clip).
	tp.Seek(2500 * time.Millisecond)
	if gate.EffectiveAlpha() != 1 || ghost.EffectiveAlpha() != 1 {
		t.Fatalf("t=2.5s alphas gate=%v ghost=%v, want 1, 1", gate.EffectiveAlpha(), ghost.EffectiveAlpha())
	}

	// t=3.5s: gate hidden between clips, ghost visible.
	tp.Seek(3500 * time.Millisecond)
	if gate.EffectiveAlpha() != 0 || ghost.EffectiveAlpha() != 1 {
		t.Fatalf("t=3.5s alphas gate=%v ghost=%v, want 0, 1", gate.EffectiveAlpha(), ghost.EffectiveAlpha())
	}

	// Scrub backward to t=0.5s: both hidden again.
	tp.Seek(500 * time.Millisecond)
	if gate.EffectiveAlpha() != 0 || ghost.EffectiveAlpha() != 0 {
		t.Fatalf("t=0.5s alphas gate=%v ghost=%v, want 0, 0", gate.EffectiveAlpha(), ghost.EffectiveAlpha())
	}

	// t=6s (end of clip touching Length): gate active, ghost hidden.
	tp.Seek(6 * time.Second)
	if gate.EffectiveAlpha() != 1 || ghost.EffectiveAlpha() != 0 {
		t.Fatalf("t=6s alphas gate=%v ghost=%v, want 1, 0", gate.EffectiveAlpha(), ghost.EffectiveAlpha())
	}

	// Reset restores original alphas (gate=1, ghost=0).
	tp.Reset()
	if gate.EffectiveAlpha() != 1 || ghost.EffectiveAlpha() != 0 {
		t.Fatalf("after Reset alphas gate=%v ghost=%v, want 1, 0", gate.EffectiveAlpha(), ghost.EffectiveAlpha())
	}
	if len(events) == 0 {
		t.Fatal("expected OnActivation callbacks")
	}
}

func TestAnimationClipRetiming(t *testing.T) {
	doc := makeSceneForTracks()
	anim := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation), Length: 1,
		Tracks: []resource.Track{{Property: "x", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 100}}}},
	}
	data, err := resource.Encode(anim)
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{"anims/linear.anim.yaml": {Data: data}}
	c := cutscene.Cutscene{Version: 2, Kind: cutscene.KindTimeline, Length: 4 * cutscene.Duration(time.Second), Tracks: []cutscene.Track{{Kind: cutscene.TrackAnimation, Target: "knight", Clips: []cutscene.Clip{{Start: 0, Duration: 4 * cutscene.Duration(time.Second), Animation: "anims/linear.anim.yaml", Speed: func() *float32 { v := float32(0.5); return &v }(), ClipOffset: cutscene.Duration(250 * time.Millisecond), Loop: true}}}}}
	tp, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc, FS: fsys})
	if err != nil {
		t.Fatal(err)
	}
	knight := &doc.Layers[0].Objects[0]
	tp.Seek(time.Second)
	if math.Abs(float64(knight.X-75)) > 1e-4 {
		t.Fatalf("t=1s x=%v, want 75", knight.X)
	}
	tp.Seek(2 * time.Second)
	if math.Abs(float64(knight.X-25)) > 1e-4 {
		t.Fatalf("t=2s x=%v, want 25", knight.X)
	}
}

func TestAnimationTrackEaseInOutHoldAndScrubbing(t *testing.T) {
	doc := makeSceneForTracks()
	anim := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Name:   "wave",
		Length: 2.0,
		Tracks: []resource.Track{
			{
				Property: "x",
				Keys: []resource.Key{
					{Time: 0, Value: 110},
					{Time: 2, Value: 110},
				},
			},
			{
				Property: "rotation",
				Keys: []resource.Key{
					{Time: 0, Value: 0},
					{Time: 2, Value: 2},
				},
			},
			{
				Property: "sprite.frame",
				Frames: []resource.FrameKey{
					{Time: 0, Frame: "wave_0"},
					{Time: 1, Frame: "wave_1"},
				},
			},
			{
				Property: "glow.intensity",
				Keys: []resource.Key{
					{Time: 0, Value: 1.0},
					{Time: 2, Value: 1.0},
				},
			},
		},
	}
	animBytes, err := resource.Encode(anim)
	if err != nil {
		t.Fatalf("Encode anim: %v", err)
	}
	fsys := fstest.MapFS{
		"anims/wave.anim.yaml": {Data: animBytes},
	}

	// Case 1: hold=false with easeIn=1s, easeOut=1s over 4s clip starting at 1s (ending at 5s).
	c := cutscene.Cutscene{
		Version: 2,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(6 * time.Second),
		Tracks: []cutscene.Track{{
			ID:     "anim-knight",
			Kind:   cutscene.TrackAnimation,
			Target: "knight",
			Clips: []cutscene.Clip{{
				Start:     cutscene.Duration(1 * time.Second),
				Duration:  cutscene.Duration(4 * time.Second),
				Animation: "anims/wave.anim.yaml",
				EaseIn:    cutscene.Duration(1 * time.Second),
				EaseOut:   cutscene.Duration(1 * time.Second),
			}},
		}},
	}
	tp, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc, FS: fsys})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	knight := &doc.Layers[0].Objects[0]

	// t=0.5s (before clip): base x=10, frame=idle_0.
	tp.Seek(500 * time.Millisecond)
	if knight.X != 10 || knight.Sprite.Frame != "idle_0" {
		t.Fatalf("t=0.5s knight x=%v frame=%q", knight.X, knight.Sprite.Frame)
	}

	// t=1.5s (local=0.5s, easeIn weight=0.5): x blends 10 -> 110 = 60, frame=wave_0.
	tp.Seek(1500 * time.Millisecond)
	if math.Abs(float64(knight.X-60)) > 1e-4 {
		t.Fatalf("t=1.5s knight x=%v, want 60", knight.X)
	}
	if knight.Sprite.Frame != "wave_0" {
		t.Fatalf("t=1.5s knight frame=%q, want wave_0", knight.Sprite.Frame)
	}

	// t=3.0s (local=2.0s, weight=1.0): x=110, rotation=2, frame=wave_1, glow.intensity=1.0.
	tp.Seek(3 * time.Second)
	if math.Abs(float64(knight.X-110)) > 1e-4 || math.Abs(float64(knight.Rotation-2)) > 1e-4 {
		t.Fatalf("t=3.0s knight x=%v rot=%v, want 110, 2", knight.X, knight.Rotation)
	}
	if knight.Sprite.Frame != "wave_1" {
		t.Fatalf("t=3.0s knight frame=%q, want wave_1", knight.Sprite.Frame)
	}
	if gotGlow := knight.Components["glow"].(map[string]any)["intensity"].(float64); math.Abs(gotGlow-1.0) > 1e-6 {
		t.Fatalf("t=3.0s glow.intensity=%v, want 1.0", gotGlow)
	}

	// t=4.5s (local=3.5s, rem=0.5s, easeOut weight=0.5): x blends 10 -> 110 = 60.
	tp.Seek(4500 * time.Millisecond)
	if math.Abs(float64(knight.X-60)) > 1e-4 {
		t.Fatalf("t=4.5s knight x=%v, want 60", knight.X)
	}

	// t=5.5s (after clip, hold=false): restored to base x=10, rotation=0, frame=idle_0, glow=0.25!
	tp.Seek(5500 * time.Millisecond)
	if knight.X != 10 || knight.Rotation != 0 || knight.Sprite.Frame != "idle_0" {
		t.Fatalf("t=5.5s not restored: x=%v rot=%v frame=%q", knight.X, knight.Rotation, knight.Sprite.Frame)
	}
	if gotGlow := knight.Components["glow"].(map[string]any)["intensity"].(float64); math.Abs(gotGlow-0.25) > 1e-6 {
		t.Fatalf("t=5.5s glow.intensity=%v, want 0.25", gotGlow)
	}

	// Case 2: hold=true keeps final pose after clip ends, and restores on backward Seek/Reset.
	cHold := cutscene.Cutscene{
		Version: 2,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(5 * time.Second),
		Tracks: []cutscene.Track{{
			ID:     "anim-hold",
			Kind:   cutscene.TrackAnimation,
			Target: "knight",
			Clips: []cutscene.Clip{{
				Start:     cutscene.Duration(1 * time.Second),
				Duration:  cutscene.Duration(2 * time.Second),
				Animation: "anims/wave.anim.yaml",
				Hold:      true,
			}},
		}},
	}
	tpHold, err := cutscene.NewTimelinePlayer(cHold, cutscene.TimelineTarget{Doc: doc, FS: fsys})
	if err != nil {
		t.Fatalf("NewTimelinePlayer hold: %v", err)
	}
	tpHold.Seek(4 * time.Second)
	if math.Abs(float64(knight.X-110)) > 1e-4 || math.Abs(float64(knight.Rotation-2)) > 1e-4 || knight.Sprite.Frame != "wave_1" {
		t.Fatalf("hold after clip failed: x=%v rot=%v frame=%q", knight.X, knight.Rotation, knight.Sprite.Frame)
	}
	tpHold.Seek(500 * time.Millisecond)
	if knight.X != 10 || knight.Rotation != 0 || knight.Sprite.Frame != "idle_0" {
		t.Fatalf("backward seek before held clip failed: x=%v rot=%v frame=%q", knight.X, knight.Rotation, knight.Sprite.Frame)
	}
}

func TestControlTrackNestedCutsceneSeekRestoresPoses(t *testing.T) {
	doc := makeSceneForTracks()
	childYAML := `version: 2
kind: timeline
length: 1s
tracks:
  - kind: actor
    target: knight
    clips:
      - start: 0s
        duration: 1s
        action: walk
        fromX: 10
        toX: 210
`
	parentYAML := `version: 2
kind: timeline
length: 3s
tracks:
  - kind: control
    clips:
      - id: sub1
        start: 1s
        duration: 1s
        cutscene: cutscenes/child.cutscene.yaml
`
	fsys := fstest.MapFS{
		"cutscenes/child.cutscene.yaml": {Data: []byte(childYAML)},
	}
	parentDoc, err := cutscene.Parse([]byte(parentYAML))
	if err != nil {
		t.Fatalf("Parse parent: %v", err)
	}
	tp, err := cutscene.NewTimelinePlayer(parentDoc, cutscene.TimelineTarget{
		Doc:          doc,
		FS:           fsys,
		CutscenePath: "cutscenes/parent.cutscene.yaml",
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer parent: %v", err)
	}
	knight := &doc.Layers[0].Objects[0]

	tp.Seek(1500 * time.Millisecond)
	if math.Abs(float64(knight.X-110)) > 1e-3 {
		t.Fatalf("Seek inside nested clip set X=%v, want 110", knight.X)
	}
	tp.Seek(500 * time.Millisecond)
	if knight.X != 10 {
		t.Fatalf("Seek before nested clip left X=%v, want base 10", knight.X)
	}
	tp.Seek(1500 * time.Millisecond)
	tp.Seek(2500 * time.Millisecond)
	if knight.X != 210 {
		t.Fatalf("Seek after nested clip left X=%v, want final 210", knight.X)
	}
}

func TestControlTrackNestedCutsceneAndCycles(t *testing.T) {
	doc := makeSceneForTracks()
	childYAML := `version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: knight
    clips:
      - start: 0s
        duration: 2s
        action: walk
        fromX: 10
        toX: 210
  - kind: dialogue
    clips:
      - start: 500ms
        duration: 1s
        line: sub.line
  - kind: signal
    markers:
      - at: 0s
        name: child_start
      - at: 1s
        name: child_mid
        onSkip: fire
`
	parentYAML := `version: 2
kind: timeline
length: 6s
skippable: true
tracks:
  - kind: signal
    markers:
      - at: 500ms
        name: parent_early
        onSkip: fire
      - at: 5s
        name: parent_late
        onSkip: fire
  - kind: control
    clips:
      - id: sub1
        start: 1s
        duration: 2s
        cutscene: cutscenes/child.cutscene.yaml
`
	fsys := fstest.MapFS{
		"cutscenes/child.cutscene.yaml":  {Data: []byte(childYAML)},
		"cutscenes/parent.cutscene.yaml": {Data: []byte(parentYAML)},
	}
	parentDoc, err := cutscene.Parse([]byte(parentYAML))
	if err != nil {
		t.Fatalf("Parse parent: %v", err)
	}
	cat := l10n.NewCatalog("en")
	cat.Set("en", "sub.line", "Nested line!")

	var signals []string
	tp, err := cutscene.NewTimelinePlayer(parentDoc, cutscene.TimelineTarget{
		Doc:          doc,
		Catalog:      cat,
		FS:           fsys,
		CutscenePath: "cutscenes/parent.cutscene.yaml",
		OnSignal: func(name string, _ map[string]any) {
			signals = append(signals, name)
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer parent: %v", err)
	}

	knight := &doc.Layers[0].Objects[0]

	// Seek inside nested clip (parent t=2s -> child local t=1s -> knight X=110, dialogue active, ZERO signals).
	tp.Seek(2 * time.Second)
	if math.Abs(float64(knight.X-110)) > 1e-3 {
		t.Fatalf("Seek(2s) knight.X = %v, want 110", knight.X)
	}
	if dl := tp.ActiveDialogue(); !dl.Active || dl.Text != "Nested line!" {
		t.Fatalf("Seek(2s) ActiveDialogue = %+v", dl)
	}
	if len(signals) != 0 {
		t.Fatalf("Seek fired signals: %v", signals)
	}

	// Reset and play with Update + Skip to verify global timeline order of parent & nested signals.
	tp.Reset()
	tp.Play()
	tp.Update(1200 * time.Millisecond) // crosses parent_early (0.5s) and child_start (1.0s)
	if !slices.Equal(signals, []string{"parent_early", "child_start"}) {
		t.Fatalf("Update(1.2s) signals = %v, want [parent_early child_start]", signals)
	}
	if !tp.Skip() {
		t.Fatal("Skip returned false")
	}
	// Skip must fire child_mid (parent t=2s) before parent_late (parent t=5s)!
	if !slices.Equal(signals, []string{"parent_early", "child_start", "child_mid", "parent_late"}) {
		t.Fatalf("after Skip signals = %v", signals)
	}

	// Cycle detection: self-cycle.
	selfYAML := `version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    clips:
      - start: 0s
        duration: 1s
        cutscene: cutscenes/self.cutscene.yaml
`
	selfDoc, err := cutscene.Parse([]byte(selfYAML))
	if err != nil {
		t.Fatalf("Parse self: %v", err)
	}
	_, err = cutscene.NewTimelinePlayer(selfDoc, cutscene.TimelineTarget{
		FS:           fstest.MapFS{"cutscenes/self.cutscene.yaml": {Data: []byte(selfYAML)}},
		CutscenePath: "cutscenes/self.cutscene.yaml",
	})
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("self-cycle err = %v, want cycle error", err)
	}

	// Cycle detection: mutual cycle A -> B -> A.
	aYAML := `version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    clips:
      - start: 0s
        duration: 1s
        cutscene: cutscenes/b.cutscene.yaml
`
	bYAML := `version: 2
kind: timeline
length: 2s
tracks:
  - kind: control
    clips:
      - start: 0s
        duration: 1s
        cutscene: cutscenes/a.cutscene.yaml
`
	aDoc, _ := cutscene.Parse([]byte(aYAML))
	_, err = cutscene.NewTimelinePlayer(aDoc, cutscene.TimelineTarget{
		FS: fstest.MapFS{
			"cutscenes/a.cutscene.yaml": {Data: []byte(aYAML)},
			"cutscenes/b.cutscene.yaml": {Data: []byte(bYAML)},
		},
		CutscenePath: "cutscenes/a.cutscene.yaml",
	})
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("mutual cycle err = %v, want cycle error", err)
	}

	// Depth cap (> MaxNestingDepth).
	depthFS := fstest.MapFS{}
	for i := 0; i <= cutscene.MaxNestingDepth+1; i++ {
		var body string
		if i <= cutscene.MaxNestingDepth {
			body = fmt.Sprintf("version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: control\n    clips:\n      - start: 0s\n        duration: 1s\n        cutscene: cutscenes/d%d.cutscene.yaml\n", i+1)
		} else {
			body = "version: 2\nkind: timeline\nlength: 2s\n"
		}
		depthFS[fmt.Sprintf("cutscenes/d%d.cutscene.yaml", i)] = &fstest.MapFile{Data: []byte(body)}
	}
	rootDoc, _ := cutscene.Parse(depthFS["cutscenes/d0.cutscene.yaml"].Data)
	_, err = cutscene.NewTimelinePlayer(rootDoc, cutscene.TimelineTarget{
		FS:           depthFS,
		CutscenePath: "cutscenes/d0.cutscene.yaml",
	})
	if err == nil || !strings.Contains(err.Error(), "maximum depth") {
		t.Fatalf("depth cap err = %v, want maximum depth error", err)
	}
}

func TestControlTrackParticlesTimeSyncAndSeek(t *testing.T) {
	doc := makeSceneForTracks()
	cfg := particles.Config{
		Rate:        60,
		LifetimeMin: 2 * time.Second,
		LifetimeMax: 2 * time.Second,
		SpeedMin:    40,
		SpeedMax:    40,
		Seed:        42,
	}
	partBytes, err := particles.MarshalConfigYAML(cfg)
	if err != nil {
		t.Fatalf("MarshalConfigYAML: %v", err)
	}
	fsys := fstest.MapFS{
		"particles/sparks.particles.yaml": {Data: partBytes},
	}

	c := cutscene.Cutscene{
		Version: 2,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(4 * time.Second),
		Tracks: []cutscene.Track{{
			ID:     "fx",
			Kind:   cutscene.TrackControl,
			Target: "gate",
			Clips: []cutscene.Clip{{
				Start:     cutscene.Duration(1 * time.Second),
				Duration:  cutscene.Duration(2 * time.Second),
				Particles: "particles/sparks.particles.yaml",
				OffsetX:   5,
				OffsetY:   -10,
			}},
		}},
	}
	var toggles []bool
	tp, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Doc: doc,
		FS:  fsys,
		OnControlParticles: func(_ cutscene.Clip, _ *particles.Emitter, active bool) {
			toggles = append(toggles, active)
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	tp.Seek(500 * time.Millisecond)
	if len(tp.ActiveParticleEmitters()) != 0 {
		t.Fatalf("expected 0 active emitters before clip")
	}

	tp.Seek(1500 * time.Millisecond)
	ems := tp.ActiveParticleEmitters()
	if len(ems) != 1 {
		t.Fatalf("expected 1 active emitter, got %d", len(ems))
	}
	if ems[0].X != 105 || ems[0].Y != 40 {
		t.Fatalf("emitter pos = (%v, %v), want (105, 40)", ems[0].X, ems[0].Y)
	}
	snapCount := len(ems[0].Particles())
	if snapCount == 0 {
		t.Fatal("expected emitted particles at local t=0.5s")
	}
	firstX := ems[0].Particles()[0].X

	// Scrub past end, then scrub back to 1.5s -> bit-for-bit identical particle state.
	tp.Seek(3500 * time.Millisecond)
	if len(tp.ActiveParticleEmitters()) != 0 {
		t.Fatal("expected 0 active emitters after clip")
	}
	tp.Seek(1500 * time.Millisecond)
	ems2 := tp.ActiveParticleEmitters()
	if len(ems2) != 1 || len(ems2[0].Particles()) != snapCount || ems2[0].Particles()[0].X != firstX {
		t.Fatalf("Seek determinism failed: count %d vs %d, firstX %v vs %v", len(ems2[0].Particles()), snapCount, ems2[0].Particles()[0].X, firstX)
	}
	if !slices.Equal(toggles, []bool{true, false, true}) {
		t.Fatalf("OnControlParticles toggles = %v, want [true false true]", toggles)
	}
}

var registerTestLightsOnce sync.Once

type lightSample struct {
	intensity float64
	color     string
	t         time.Duration
	weight    float64
	resetCnt  int
}

var lastLightSample *lightSample

func ensureTestLightsRegistered(t *testing.T) {
	t.Helper()
	var regErr error
	registerTestLightsOnce.Do(func() {
		regErr = cutscene.RegisterTrackKind(cutscene.TrackKindSpec{
			Kind:  "testgame.lights",
			Label: "Lights",
			New: func(ctx cutscene.TrackClipContext) (cutscene.TrackEvaluator, error) {
				rawInt, ok := ctx.Clip.Custom["intensity"]
				if !ok {
					return nil, loaderr.Errorf("intensity", "set custom.intensity to a number in [0, 2]", "missing required intensity")
				}
				var intensity float64
				switch v := rawInt.(type) {
				case float64:
					intensity = v
				case int:
					intensity = float64(v)
				default:
					return nil, loaderr.Errorf("intensity", "set custom.intensity to a number", "intensity must be a number")
				}
				if intensity < 0 || intensity > 2 {
					return nil, loaderr.Errorf("intensity", "set custom.intensity within [0, 2]", "intensity %v out of range", intensity)
				}
				colorStr, _ := ctx.Clip.Custom["color"].(string)
				sample := &lightSample{color: colorStr}
				if ctx.Target != nil {
					lastLightSample = sample
				}
				return &testLightEval{intensity: intensity, sample: sample}, nil
			},
		})
	})
	if regErr != nil {
		t.Fatalf("RegisterTrackKind: %v", regErr)
	}
}

type testLightEval struct {
	intensity float64
	sample    *lightSample
}

func (e *testLightEval) Evaluate(t time.Duration, weight float64) {
	e.sample.t = t
	e.sample.weight = weight
	e.sample.intensity = e.intensity * weight
}

func (e *testLightEval) Reset() {
	e.sample.resetCnt++
	e.sample.intensity = 0
}

func TestCustomTrackKindRegistrationRoundTripAndEvaluate(t *testing.T) {
	// Registration validation errors.
	if err := cutscene.RegisterTrackKind(cutscene.TrackKindSpec{Kind: "camera", New: func(cutscene.TrackClipContext) (cutscene.TrackEvaluator, error) { return nil, nil }}); err == nil {
		t.Fatal("expected error overriding built-in kind")
	}
	if err := cutscene.RegisterTrackKind(cutscene.TrackKindSpec{Kind: "lights", New: func(cutscene.TrackClipContext) (cutscene.TrackEvaluator, error) { return nil, nil }}); err == nil {
		t.Fatal("expected error for non-namespaced kind")
	}
	if err := cutscene.RegisterTrackKind(cutscene.TrackKindSpec{Kind: "BadNS.lights", New: func(cutscene.TrackClipContext) (cutscene.TrackEvaluator, error) { return nil, nil }}); err == nil {
		t.Fatal("expected error for uppercase namespace")
	}
	if err := cutscene.RegisterTrackKind(cutscene.TrackKindSpec{Kind: "goodns.lights", New: nil}); err == nil {
		t.Fatal("expected error for nil factory")
	}

	// Unregistered namespaced kind fails with clear error naming kind and namespace.
	unregYAML := `version: 2
kind: timeline
length: 4s
tracks:
  - kind: missingmod.lights
    clips:
      - start: 0s
        duration: 1s
        custom:
          intensity: 0.5
`
	if _, err := cutscene.Parse([]byte(unregYAML)); err == nil || !strings.Contains(err.Error(), "missingmod.lights") || !strings.Contains(err.Error(), "missingmod") {
		t.Fatalf("unregistered kind err = %v, want missingmod.lights and namespace", err)
	}

	ensureTestLightsRegistered(t)

	// Duplicate registration fails.
	if err := cutscene.RegisterTrackKind(cutscene.TrackKindSpec{
		Kind: "testgame.lights",
		New: func(cutscene.TrackClipContext) (cutscene.TrackEvaluator, error) {
			return cutscene.TrackEvaluatorFunc(func(time.Duration, float64) {}), nil
		},
	}); err == nil {
		t.Fatal("expected error registering duplicate track kind")
	}

	// Invalid custom field fails at Parse time with field path.
	badCustom := `version: 2
kind: timeline
length: 4s
tracks:
  - kind: testgame.lights
    clips:
      - start: 0s
        duration: 2s
        custom:
          intensity: 5
`
	_, err := cutscene.Parse([]byte(badCustom))
	if err == nil {
		t.Fatal("expected Parse error for out-of-range custom.intensity")
	}
	var le *loaderr.Error
	if !errors.As(err, &le) || !strings.Contains(le.Field, "custom.intensity") {
		t.Fatalf("expected loaderr on custom.intensity, got %v (field=%q)", err, func() string {
			if le != nil {
				return le.Field
			}
			return ""
		}())
	}

	// Valid custom track round-trips deterministically through Parse and Encode.
	validYAML := `# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
length: 5s
tracks:
  - id: lights
    name: Stage Lights
    kind: testgame.lights
    clips:
      - id: fade1
        start: 1s
        duration: 2s
        easeIn: 500ms
        easeOut: 500ms
        custom:
          color: '#ffcc88'
          intensity: 1.5
          nested:
            a: 1
            b: 2
`
	c, err := cutscene.Parse([]byte(validYAML))
	if err != nil {
		t.Fatalf("Parse valid custom track: %v", err)
	}
	enc1, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode custom track: %v", err)
	}
	c2, err := cutscene.Parse(enc1)
	if err != nil {
		t.Fatalf("re-Parse custom track: %v", err)
	}
	enc2, err := cutscene.Encode(c2)
	if err != nil {
		t.Fatalf("re-Encode custom track: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("custom track round-trip mismatch:\n%s\n---\n%s", enc1, enc2)
	}

	// Runtime Evaluate(t, weight) and Reset().
	lastLightSample = nil
	tp, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{})
	if err != nil {
		t.Fatalf("NewTimelinePlayer custom: %v", err)
	}
	if lastLightSample == nil {
		t.Fatal("expected custom factory to construct live evaluator")
	}
	tp.Seek(1250 * time.Millisecond) // local=250ms, easeIn=500ms -> weight=0.5 -> intensity=0.75
	if lastLightSample.t != 250*time.Millisecond || math.Abs(lastLightSample.weight-0.5) > 1e-6 || math.Abs(lastLightSample.intensity-0.75) > 1e-6 {
		t.Fatalf("t=1.25s sample = %+v, want t=250ms weight=0.5 intensity=0.75", lastLightSample)
	}
	tp.Seek(2 * time.Second) // local=1s, weight=1.0 -> intensity=1.5
	if math.Abs(lastLightSample.weight-1.0) > 1e-6 || math.Abs(lastLightSample.intensity-1.5) > 1e-6 {
		t.Fatalf("t=2.0s sample = %+v", lastLightSample)
	}
	tp.Seek(4 * time.Second) // outside clip -> Reset() called
	if lastLightSample.resetCnt != 1 || lastLightSample.intensity != 0 {
		t.Fatalf("leaving clip did not reset evaluator: %+v", lastLightSample)
	}
}

func TestTimelineReentrantCallbacksAndEdgeCases(t *testing.T) {
	// 1. Re-entrant Stop / Reset / Seek inside OnSignal must abort remaining signals from the same step.
	c := cutscene.Cutscene{
		Version:   2,
		Kind:      cutscene.KindTimeline,
		Length:    cutscene.Duration(5 * time.Second),
		Skippable: true,
		Tracks: []cutscene.Track{
			{
				ID:   "sig",
				Kind: cutscene.TrackSignal,
				Markers: []cutscene.Marker{
					{At: cutscene.Duration(1 * time.Second), Name: "first"},
					{At: cutscene.Duration(2 * time.Second), Name: "second"},
					{At: cutscene.Duration(4 * time.Second), Name: "late_skip", OnSkip: cutscene.SkipFire},
				},
			},
		},
	}

	var tp *cutscene.TimelinePlayer
	var got []string
	var err error
	tp, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		OnSignal: func(name string, _ map[string]any) {
			got = append(got, name)
			if name == "first" {
				tp.Reset()
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tp.Play()
	tp.Update(3 * time.Second)
	if !slices.Equal(got, []string{"first"}) {
		t.Fatalf("re-entrant Reset inside OnSignal still fired subsequent signals: %v", got)
	}
	if tp.Playing() || tp.Done() || tp.Time() != 0 {
		t.Fatalf("player state after re-entrant Reset: playing=%v done=%v time=%v", tp.Playing(), tp.Done(), tp.Time())
	}

	// Re-entrant Skip inside OnSignal fires remaining onSkip: fire markers once, not "second".
	got = nil
	tp, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		OnSignal: func(name string, _ map[string]any) {
			got = append(got, name)
			if name == "first" {
				tp.Skip()
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tp.Play()
	tp.Update(3 * time.Second)
	if !slices.Equal(got, []string{"first", "late_skip"}) {
		t.Fatalf("re-entrant Skip inside OnSignal = %v, want [first late_skip]", got)
	}

	// Re-entrant Stop inside OnActivation prevents signals in the same step from firing.
	got = nil
	cAct := cutscene.Cutscene{
		Version: 2,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(3 * time.Second),
		Tracks: []cutscene.Track{
			{
				ID:     "act",
				Kind:   cutscene.TrackActivation,
				Target: "gate",
				Clips:  []cutscene.Clip{{Start: cutscene.Duration(time.Second), Duration: cutscene.Duration(time.Second)}},
			},
			{
				ID:   "sig",
				Kind: cutscene.TrackSignal,
				Markers: []cutscene.Marker{
					{At: cutscene.Duration(1500 * time.Millisecond), Name: "should_not_fire"},
				},
			},
		},
	}
	tp, err = cutscene.NewTimelinePlayer(cAct, cutscene.TimelineTarget{
		Doc: makeSceneForTracks(),
		OnActivation: func(_ string, active bool) {
			if active {
				tp.Stop()
			}
		},
		OnSignal: func(name string, _ map[string]any) {
			got = append(got, name)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tp.Play()
	tp.Update(1500 * time.Millisecond)
	if len(got) != 0 {
		t.Fatalf("Stop inside OnActivation did not suppress signals in same step: %v", got)
	}
	if !tp.Done() {
		t.Fatal("expected player to be Done after Stop inside OnActivation")
	}

	// 2. Diamond DAG exponential nested cutscene blowup is rejected promptly.
	dagFS := fstest.MapFS{}
	for level := range cutscene.MaxNestingDepth {
		next := fmt.Sprintf("cutscenes/lvl_%d.cutscene.yaml", level+1)
		dagFS[fmt.Sprintf("cutscenes/lvl_%d.cutscene.yaml", level)] = &fstest.MapFile{
			Data: []byte(fmt.Sprintf(`version: 2
kind: timeline
length: 4s
tracks:
  - kind: control
    clips:
      - start: 0s
        duration: 1s
        cutscene: %s
      - start: 1s
        duration: 1s
        cutscene: %s
      - start: 2s
        duration: 1s
        cutscene: %s
`, next, next, next)),
		}
	}
	dagFS[fmt.Sprintf("cutscenes/lvl_%d.cutscene.yaml", cutscene.MaxNestingDepth)] = &fstest.MapFile{
		Data: []byte("version: 2\nkind: timeline\nlength: 1s\n"),
	}
	rootDAG, err := cutscene.Parse(dagFS["cutscenes/lvl_0.cutscene.yaml"].Data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cutscene.NewTimelinePlayer(rootDAG, cutscene.TimelineTarget{
		FS:           dagFS,
		CutscenePath: "cutscenes/lvl_0.cutscene.yaml",
	}); err == nil || !strings.Contains(err.Error(), "maximum total nested instances") {
		t.Fatalf("diamond DAG NewTimelinePlayer err = %v, want max total nested instances error", err)
	}

	// 3. Path traversal in animation, cutscene, and particles paths is rejected.
	for _, tc := range []struct {
		name string
		c    cutscene.Cutscene
	}{
		{
			name: "animation traversal",
			c: cutscene.Cutscene{
				Version: 2, Kind: cutscene.KindTimeline, Length: cutscene.Duration(time.Second),
				Tracks: []cutscene.Track{{
					Kind: cutscene.TrackAnimation, Target: "knight",
					Clips: []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(time.Second), Animation: "../escape.anim.yaml"}},
				}},
			},
		},
		{
			name: "cutscene traversal",
			c: cutscene.Cutscene{
				Version: 2, Kind: cutscene.KindTimeline, Length: cutscene.Duration(time.Second),
				Tracks: []cutscene.Track{{
					Kind:  cutscene.TrackControl,
					Clips: []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(time.Second), Cutscene: "../escape.cutscene.yaml"}},
				}},
			},
		},
		{
			name: "particles traversal",
			c: cutscene.Cutscene{
				Version: 2, Kind: cutscene.KindTimeline, Length: cutscene.Duration(time.Second),
				Tracks: []cutscene.Track{{
					Kind:  cutscene.TrackControl,
					Clips: []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(time.Second), Particles: "../escape.particles.yaml"}},
				}},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := cutscene.NewTimelinePlayer(tc.c, cutscene.TimelineTarget{
				Doc: makeSceneForTracks(),
				FS:  fstest.MapFS{},
			}); err == nil || !strings.Contains(err.Error(), "invalid asset path") {
				t.Fatalf("%s err = %v, want invalid asset path", tc.name, err)
			}
		})
	}

	// 4. Particle control Seek is bit-for-bit order-independent across non-grid timestamps and bounded on huge Seek.
	hugeCut := cutscene.Cutscene{
		Version: 2,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(10000 * time.Hour),
		Tracks: []cutscene.Track{{
			Kind: cutscene.TrackControl,
			Clips: []cutscene.Clip{{
				Start:     0,
				Duration:  cutscene.Duration(10000 * time.Hour),
				Particles: "particles/sparks.particles.yaml",
			}},
		}},
	}
	partFS := fstest.MapFS{
		"particles/sparks.particles.yaml": {Data: []byte("version: 1\nseed: 42\nrate: 60\nlifetimeMin: 1s\nlifetimeMax: 1s\nspeedMin: 10\nspeedMax: 20\n")},
	}
	pDirect, err := cutscene.NewTimelinePlayer(hugeCut, cutscene.TimelineTarget{FS: partFS})
	if err != nil {
		t.Fatal(err)
	}
	pStepped, err := cutscene.NewTimelinePlayer(hugeCut, cutscene.TimelineTarget{FS: partFS})
	if err != nil {
		t.Fatal(err)
	}
	pDirect.Seek(35 * time.Millisecond)
	pStepped.Seek(25 * time.Millisecond)
	pStepped.Seek(35 * time.Millisecond)
	e1 := pDirect.ActiveParticleEmitters()[0].Particles()
	e2 := pStepped.ActiveParticleEmitters()[0].Particles()
	if len(e1) != len(e2) || len(e1) == 0 {
		t.Fatalf("particle count mismatch: direct=%d stepped=%d", len(e1), len(e2))
	}
	for i := range e1 {
		if e1[i].X != e2[i].X || e1[i].Y != e2[i].Y || e1[i].Age != e2[i].Age {
			t.Fatalf("particle[%d] mismatch after fractional forward seek: direct=%+v stepped=%+v", i, e1[i], e2[i])
		}
	}
	// Huge Seek must complete promptly (bounded simulation ticks).
	pDirect.Seek(10000 * time.Hour)
	if len(pDirect.ActiveParticleEmitters()) != 1 {
		t.Fatal("expected active emitter after huge Seek")
	}
}

func TestAnimationClipRetimingValidation(t *testing.T) {
	base := `version: 2
kind: timeline
length: 2s
tracks:
  - kind: animation
    target: knight
    clips:
      - start: 0s
        duration: 2s
        animation: anims/a.anim.yaml
`
	for name, extra := range map[string]string{"zero speed": "        speed: 0\n", "negative offset": "        clipOffset: -1ms\n"} {
		if _, err := cutscene.Parse([]byte(base + extra)); err == nil || !strings.Contains(err.Error(), "tracks[0].clips[0]") {
			t.Fatalf("%s: err=%v", name, err)
		}
	}
	anim := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: []resource.Track{{Property: "x", Keys: []resource.Key{{Time: 0, Value: 0}}}}}
	data, err := resource.Encode(anim)
	if err != nil {
		t.Fatal(err)
	}
	c := cutscene.Cutscene{Version: 2, Kind: cutscene.KindTimeline, Length: 2 * cutscene.Duration(time.Second), Tracks: []cutscene.Track{{Kind: cutscene.TrackAnimation, Target: "knight", Clips: []cutscene.Clip{{Duration: 2 * cutscene.Duration(time.Second), Animation: "a.anim.yaml", ClipOffset: 2 * cutscene.Duration(time.Second)}}}}}
	_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: makeSceneForTracks(), LoadAnimation: func(string) (*resource.Animation, error) { return resource.ParseAs[*resource.Animation](data) }})
	var fieldErr *cutscene.TimelineFieldError
	if err == nil || !errors.As(err, &fieldErr) || fieldErr.Field != "tracks[0].clips[0].clipOffset" {
		t.Fatalf("offset beyond animation length err=%v field=%v", err, fieldErr)
	}

}

func TestAnimationClipRetimingRejectedOnOtherKinds(t *testing.T) {
	ensureFieldErrorKindRegistered(t)
	head := "version: 2\nkind: timeline\nlength: 2s\ntracks:\n"
	for name, track := range map[string]string{
		"control":  "  - kind: control\n    clips:\n      - {start: 0s, duration: 1s, cutscene: child.cutscene.yaml, clipOffset: 1s}\n",
		"ik":       "  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n    clips:\n      - {start: 0s, duration: 1s, target: goal, clipOffset: 1s}\n",
		"aim":      "  - kind: aim\n    target: turret\n    clips:\n      - {start: 0s, duration: 1s, target: ship, clipOffset: 1s}\n",
		"custom":   "  - kind: testfield.player\n    clips:\n      - {start: 0s, duration: 1s, clipOffset: 1s}\n",
		"splineik": "  - kind: splineik\n    chain: [a, b]\n    clips:\n      - {start: 0s, duration: 1s, path: curve, clipOffset: 1s}\n",
		"ragdoll":  "  - kind: ragdoll\n    target: hips\n    clips:\n      - {start: 0s, duration: 1s, clipOffset: 1s}\n",
		"copy":     "  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: xz, clipOffset: 1s}\n",
		"driver":   "  - kind: driver\n    target: wheel\n    property: rotZ\n    expr: \"1\"\n    clips:\n      - {start: 0s, duration: 1s, clipOffset: 1s}\n",
	} {
		if _, err := cutscene.Parse([]byte(head + track)); err == nil || !strings.Contains(err.Error(), "uses fields belonging to") {
			t.Errorf("%s clip with clipOffset: err=%v, want foreign field refusal", name, err)
		}
	}
}

func TestAnimationClipRetimingRoundTrip(t *testing.T) {
	src := `version: 2
kind: timeline
length: 4s
tracks:
  - kind: animation
    target: knight
    clips:
      - start: 0s
        duration: 4s
        animation: anims/linear.anim.yaml
        speed: 0.5
        clipOffset: 250ms
        loop: true
`
	c, err := cutscene.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := cutscene.Encode(c)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := cutscene.Parse(out)
	if err != nil {
		t.Fatalf("re-parse encoded cutscene: %v\n%s", err, out)
	}
	cl := c2.Tracks[0].Clips[0]
	if cl.Speed == nil || *cl.Speed != 0.5 || time.Duration(cl.ClipOffset) != 250*time.Millisecond || !cl.Loop {
		t.Fatalf("round trip clip = speed %v clipOffset %v loop %v\n%s", cl.Speed, time.Duration(cl.ClipOffset), cl.Loop, out)
	}
	out2, err := cutscene.Encode(c2)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, out2) {
		t.Fatalf("second encode differs:\n%s\nvs\n%s", out, out2)
	}
}

func TestAnimationClipRetimingSpeedValidation(t *testing.T) {
	base := "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: animation\n    target: knight\n    clips:\n      - {start: 0s, duration: 2s, animation: a.anim.yaml, speed: %s}\n"
	for _, v := range []string{"0", "-1"} {
		_, err := cutscene.Parse([]byte(fmt.Sprintf(base, v)))
		var le *loaderr.Error
		if err == nil || !errors.As(err, &le) || le.Field != "tracks[0].clips[0].speed" || !strings.Contains(err.Error(), "speed must be positive") {
			t.Errorf("speed %s: err=%v, want positive speed refusal at tracks[0].clips[0].speed", v, err)
		}
	}
}

func retimedAnimFS(t *testing.T, loop bool) fstest.MapFS {
	t.Helper()
	anim := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation), Length: 1, Loop: loop,
		Tracks: []resource.Track{
			{Property: "x", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 100}}},
			{Property: "sprite.frame", Frames: []resource.FrameKey{{Time: 0, Frame: "a"}, {Time: 0.5, Frame: "b"}}},
		},
	}
	data, err := resource.Encode(anim)
	if err != nil {
		t.Fatal(err)
	}
	return fstest.MapFS{"anims/linear.anim.yaml": {Data: data}}
}

func TestAnimationClipRetimingHoldPastEnd(t *testing.T) {
	doc := makeSceneForTracks()
	c := cutscene.Cutscene{Version: 2, Kind: cutscene.KindTimeline, Length: 4 * cutscene.Duration(time.Second), Tracks: []cutscene.Track{{Kind: cutscene.TrackAnimation, Target: "knight", Clips: []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(time.Second), Animation: "anims/linear.anim.yaml", Speed: f32Ptr(0.5), ClipOffset: cutscene.Duration(100 * time.Millisecond), Hold: true}}}}}
	tp, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc, FS: retimedAnimFS(t, false)})
	if err != nil {
		t.Fatal(err)
	}
	knight := &doc.Layers[0].Objects[0]
	tp.Seek(3 * time.Second)
	// Held at local = duration: 0.1 + 1 * 0.5 = 0.6 resource seconds.
	if math.Abs(float64(knight.X-60)) > 1e-3 || knight.Sprite.Frame != "b" {
		t.Fatalf("held x=%v frame=%q, want 60 and b", knight.X, knight.Sprite.Frame)
	}
}

// Seek(t) must leave the scene exactly as Play followed by stepped Update reaching t, for times before, inside, between and after retimed clips with eases and a frame track.
func TestAnimationClipRetimingSeekMatchesStepping(t *testing.T) {
	for _, resLoop := range []bool{false, true} {
		clips := []cutscene.Clip{
			{Start: cutscene.Duration(500 * time.Millisecond), Duration: cutscene.Duration(1500 * time.Millisecond), Animation: "anims/linear.anim.yaml", Speed: f32Ptr(1.7), ClipOffset: cutscene.Duration(300 * time.Millisecond), EaseIn: cutscene.Duration(400 * time.Millisecond), EaseOut: cutscene.Duration(300 * time.Millisecond)},
			{Start: cutscene.Duration(2500 * time.Millisecond), Duration: cutscene.Duration(2 * time.Second), Animation: "anims/linear.anim.yaml", Speed: f32Ptr(0.35), ClipOffset: cutscene.Duration(900 * time.Millisecond), Loop: true, EaseIn: cutscene.Duration(200 * time.Millisecond)},
		}
		c := cutscene.Cutscene{Version: 2, Kind: cutscene.KindTimeline, Length: 6 * cutscene.Duration(time.Second), Tracks: []cutscene.Track{{Kind: cutscene.TrackAnimation, Target: "knight", Clips: clips}}}
		const step = 1000 * time.Second / 60
		for _, at := range []time.Duration{200 * time.Millisecond, 700 * time.Millisecond, 1400 * time.Millisecond, 2200 * time.Millisecond, 3 * time.Second, 4400 * time.Millisecond, 5500 * time.Millisecond} {
			at = at / step * step
			seekDoc := makeSceneForTracks()
			seeker, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: seekDoc, FS: retimedAnimFS(t, resLoop)})
			if err != nil {
				t.Fatal(err)
			}
			seeker.Seek(at)
			stepDoc := makeSceneForTracks()
			stepper, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: stepDoc, FS: retimedAnimFS(t, resLoop)})
			if err != nil {
				t.Fatal(err)
			}
			stepper.Play()
			for e := time.Duration(0); e < at; e += step {
				stepper.Update(step)
			}
			got, want := seekDoc.Layers[0].Objects[0], stepDoc.Layers[0].Objects[0]
			if math.Float32bits(got.X) != math.Float32bits(want.X) || got.Sprite.Frame != want.Sprite.Frame {
				t.Errorf("resource loop=%v at=%v: Seek x=%v frame=%q, stepped x=%v frame=%q", resLoop, at, got.X, got.Sprite.Frame, want.X, want.Sprite.Frame)
			}
		}
	}
}
