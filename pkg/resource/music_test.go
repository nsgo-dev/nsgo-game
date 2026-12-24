package resource_test

import (
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

func TestMusicRoundTrip(t *testing.T) {
	const canonical = `# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: music
version: 1
name: Dungeon
bpm: 120
beatsPerBar: 4
clips:
  - name: explore
    source: music/explore.wav
    loop: true
  - name: combat
    stems:
      - music/drums.wav
      - music/lead.wav
    loop: true
  - name: sting
    source: music/sting.wav
    next: combat
  - name: hit
    source: music/hit.wav
transitions:
  - from: explore
    to: combat
    at: bar
    enter: sameTime
    fadeOut: 0.5
    via: sting
  - from: '*'
    to: explore
    at: immediate
    enter: sameBar
    fadeIn: 1
stingers:
  - clip: hit
  - clip: sting
    at: bar
playlist:
  order: shuffle
  crossfade: 2
  seed: 9
`
	m, err := resource.ParseAs[*resource.Music]([]byte(canonical))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Clips) != 4 || m.Playlist == nil || m.Playlist.Seed != 9 {
		t.Fatalf("music not decoded: %+v", m)
	}
	enc1, err := resource.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	if string(enc1) != canonical {
		t.Fatalf("Encode mismatch:\ngot:\n%s\nwant:\n%s", enc1, canonical)
	}
	m2, err := resource.ParseAs[*resource.Music](enc1)
	if err != nil {
		t.Fatal(err)
	}
	enc2, err := resource.Encode(m2)
	if err != nil {
		t.Fatal(err)
	}
	if string(enc2) != string(enc1) {
		t.Fatalf("second round-trip differed:\nfirst:\n%s\nsecond:\n%s", enc1, enc2)
	}

	// Verify conversion to sound.MusicPiece (and satisfaction of sound.MusicPieceSource).
	var src sound.MusicPieceSource = m
	piece := src.MusicPiece()
	if piece.Name != "Dungeon" || piece.BPM != 120 || piece.BeatsPerBar != 4 {
		t.Fatalf("MusicPiece header = %+v", piece)
	}
	if len(piece.Clips) != 4 || !slices.Equal(piece.Clips[1].Stems, []string{"music/drums.wav", "music/lead.wav"}) {
		t.Fatalf("MusicPiece clips = %+v", piece.Clips)
	}
	if len(piece.Transitions) != 2 || piece.Transitions[0].At != sound.TransitionBar || piece.Transitions[0].Via != "sting" || piece.Transitions[1].At != sound.TransitionImmediate {
		t.Fatalf("MusicPiece transitions = %+v", piece.Transitions)
	}
	if piece.Transitions[0].Enter != sound.EnterSameTime || piece.Transitions[1].Enter != sound.EnterSameBar {
		t.Fatalf("MusicPiece transition entries = %q, %q, want sameTime and sameBar", piece.Transitions[0].Enter, piece.Transitions[1].Enter)
	}
	if want := []sound.MusicStinger{{Clip: "hit"}, {Clip: "sting", At: sound.TransitionBar}}; !slices.Equal(piece.Stingers, want) {
		t.Fatalf("MusicPiece stingers = %+v, want %+v", piece.Stingers, want)
	}
	if piece.Playlist == nil || piece.Playlist.Order != sound.PlaylistShuffle || piece.Playlist.Seed != 9 {
		t.Fatalf("MusicPiece playlist = %+v", piece.Playlist)
	}

	// Verify Library.Music helper.
	lib := resource.NewLibrary(fstest.MapFS{
		"music/dungeon.music.yaml": {Data: []byte(canonical)},
	})
	loaded, err := lib.Music("music/dungeon.music.yaml")
	if err != nil {
		t.Fatalf("Library.Music: %v", err)
	}
	if loaded.Name != "Dungeon" {
		t.Fatalf("loaded.Name = %q, want Dungeon", loaded.Name)
	}
}

func TestMusicSequentialOrderRoundTrip(t *testing.T) {
	const doc = `# yaml-language-server: $schema=https://nsgo.games/schemas/resource.v1.json
type: music
version: 1
bpm: 100
beatsPerBar: 3
clips:
  - name: a
    source: music/a.wav
  - name: b
    source: music/b.wav
playlist:
  order: sequential
  crossfade: 1.5
`
	m, err := resource.ParseAs[*resource.Music]([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	out, err := resource.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != doc {
		t.Fatalf("sequential round-trip mismatch:\ngot:\n%s\nwant:\n%s", out, doc)
	}
}

func TestMusicRefusesInvalidPieces(t *testing.T) {
	const head = "type: music\nversion: 1\nbpm: 120\nbeatsPerBar: 4\n"
	const clips = "clips:\n  - {name: explore, source: music/explore.wav}\n  - {name: combat, source: music/combat.wav}\n"
	for _, tc := range []struct{ name, body, field string }{
		{"NaNBPM", "type: music\nversion: 1\nbpm: .nan\nbeatsPerBar: 4\n" + clips, "bpm"},
		{"InfBPM", "type: music\nversion: 1\nbpm: .inf\nbeatsPerBar: 4\n" + clips, "bpm"},
		{"ZeroBPM", "type: music\nversion: 1\nbpm: 0\nbeatsPerBar: 4\n" + clips, "bpm"},
		{"ZeroBeatsPerBar", "type: music\nversion: 1\nbpm: 120\nbeatsPerBar: 0\n" + clips, "beatsPerBar"},
		{"NoClips", head, "clips"},
		{"DuplicateClipName", head + "clips:\n  - {name: a, source: a.wav}\n  - {name: a, source: b.wav}\n", "clips[1].name"},
		{"ReservedWildcardClipName", head + "clips:\n  - {name: '*', source: a.wav}\n", "clips[0].name"},
		{"ClipWithoutAudio", head + "clips:\n  - {name: explore}\n", "clips[0]"},
		{"ClipWithSourceAndStems", head + "clips:\n  - {name: explore, source: a.wav, stems: [b.wav]}\n", "clips[0]"},
		{"PathTraversalSource", head + "clips:\n  - {name: explore, source: ../secret.wav}\n", "clips[0].source"},
		{"PathTraversalStem", head + "clips:\n  - {name: combat, stems: [music/a.wav, ../secret.wav]}\n", "clips[0].stems[1]"},
		{"NegativeLoopStart", head + "clips:\n  - {name: a, source: a.wav, loop: true, loopStart: -1}\n", "clips[0].loopStart"},
		{"InfLoopEnd", head + "clips:\n  - {name: a, source: a.wav, loop: true, loopEnd: .inf}\n", "clips[0].loopEnd"},
		{"LoopEndBeforeStart", head + "clips:\n  - {name: a, source: a.wav, loop: true, loopStart: 4, loopEnd: 4}\n", "clips[0].loopEnd"},
		{"RegionWithoutLoop", head + "clips:\n  - {name: a, source: a.wav, loopStart: 2}\n", "clips[0].loop"},
		{"UnknownNext", head + "clips:\n  - {name: sting, source: music/sting.wav, next: boss}\n", "clips[0].next"},
		{"UnknownFrom", head + clips + "transitions:\n  - {from: boss, to: combat, at: bar}\n", "transitions[0].from"},
		{"UnknownTo", head + clips + "transitions:\n  - {from: explore, to: boss, at: bar}\n", "transitions[0].to"},
		{"UnknownVia", head + clips + "transitions:\n  - {from: explore, to: combat, at: bar, via: sting}\n", "transitions[0].via"},
		{"BadAt", head + clips + "transitions:\n  - {from: '*', to: combat, at: soon}\n", "transitions[0].at"},
		{"BadEnter", head + clips + "transitions:\n  - {from: explore, to: combat, at: bar, enter: sameBeat}\n", "transitions[0].enter"},
		{"UnknownStingerClip", head + clips + "stingers:\n  - {clip: hit}\n", "stingers[0].clip"},
		{"LoopingStinger", head + "clips:\n  - {name: explore, source: music/explore.wav, loop: true}\n  - {name: hit, source: music/hit.wav}\nstingers:\n  - {clip: hit}\n  - {clip: explore}\n", "stingers[1].clip"},
		{"DuplicateStinger", head + clips + "stingers:\n  - {clip: combat}\n  - {clip: combat, at: bar}\n", "stingers[1].clip"},
		{"BadStingerAt", head + clips + "stingers:\n  - {clip: combat, at: clipEnd}\n", "stingers[0].at"},
		{"NegativeFade", head + clips + "transitions:\n  - {from: explore, to: combat, at: beat, fadeIn: -1}\n", "transitions[0].fadeIn"},
		{"NaNFadeOut", head + clips + "transitions:\n  - {from: explore, to: combat, at: beat, fadeOut: .nan}\n", "transitions[0].fadeOut"},
		{"BadPlaylistOrder", head + clips + "playlist: {order: random}\n", "playlist.order"},
		{"NegativeCrossfade", head + clips + "playlist: {order: linear, crossfade: -2}\n", "playlist.crossfade"},
		{"InfCrossfade", head + clips + "playlist: {order: shuffle, crossfade: .inf}\n", "playlist.crossfade"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte(tc.body))
			e, ok := loaderr.As(err)
			if !ok || e.Field != tc.field {
				t.Fatalf("Parse err = %v, want a *loaderr.Error at %s", err, tc.field)
			}
		})
	}
	if _, err := resource.Parse([]byte(head + clips + "transitions:\n  - {from: '*', to: explore, at: clipEnd, fadeIn: 1}\n")); err != nil {
		t.Fatalf("wildcard transition: %v", err)
	}
	if _, err := resource.Parse([]byte(head + clips + "unknownKey: true\n")); err == nil {
		t.Fatal("expected unknown field to be refused")
	}
}

// TestMusicClipLoopRegion checks that a clip's loop region survives an encode and reaches the runtime piece (#5065).
func TestMusicClipLoopRegion(t *testing.T) {
	m, err := resource.ParseAs[*resource.Music]([]byte("type: music\nversion: 1\nbpm: 120\nbeatsPerBar: 4\nclips:\n  - name: level\n    source: music/level.wav\n    loop: true\n    loopStart: 2.000125\n    loopEnd: 610.5\n"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := resource.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	again, err := resource.ParseAs[*resource.Music](b)
	if err != nil {
		t.Fatal(err)
	}
	if c := again.MusicPiece().Clips[0]; !c.Loop || c.LoopStart != 2.000125 || c.LoopEnd != 610.5 {
		t.Fatalf("clip = %+v, want a loop from 2.000125 to 610.5", c)
	}
}
