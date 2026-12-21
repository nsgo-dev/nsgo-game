package main

import (
	"bytes"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/rhythm"
)

// TestSongsFileIsCanonical keeps songs.yaml in the form EncodeSongs writes, so an edit by hand and one by a tool read the same in review.
func TestSongsFileIsCanonical(t *testing.T) {
	canonical, err := EncodeSongs(Songs.SongFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(canonical, songsYAML) {
		t.Fatalf("songs.yaml is not in its canonical form; replace it with:\n%s", canonical)
	}
	back, err := ParseSongs(canonical)
	if err != nil || !reflect.DeepEqual(back, Songs.SongFile) {
		t.Fatalf("the canonical form reads back as %+v, %v", back, err)
	}
}

// TestBeatMapsAreCanonical keeps each song's beat map in the form rhythm.EncodeBeatMap writes.
func TestBeatMapsAreCanonical(t *testing.T) {
	files := mustSub(songFiles, "songs")
	for _, s := range Songs.Songs {
		data, err := fs.ReadFile(files, s.BeatMap)
		if err != nil {
			t.Fatal(err)
		}
		m, err := rhythm.ParseBeatMap(data)
		if err != nil {
			t.Fatal(err)
		}
		canonical, err := rhythm.EncodeBeatMap(m)
		if err != nil || !bytes.Equal(canonical, data) {
			t.Fatalf("%s is not in its canonical form (%v); replace it with:\n%s", s.BeatMap, err, canonical)
		}
	}
}

// TestChartsAreCanonical keeps each chart in the form rhythm.EncodeChart writes, so a chart a tool generates and one edited by hand read the same in review.
func TestChartsAreCanonical(t *testing.T) {
	files := mustSub(songFiles, "songs")
	for si, s := range Songs.Songs {
		for ci, name := range s.Charts {
			data, err := fs.ReadFile(files, name)
			if err != nil {
				t.Fatal(err)
			}
			canonical, err := rhythm.EncodeChart(&Songs.Tracks[si].Charts[ci])
			if err != nil || !bytes.Equal(canonical, data) {
				t.Fatalf("%s is not in its canonical form (%v); replace it with:\n%s", name, err, canonical)
			}
		}
	}
}

// TestChartsAreFair checks what a chart's format does not: every note starts after the lead-in has shown it, and two notes of a lane are far enough apart that a hit judged good for one is never in reach of the other.
func TestChartsAreFair(t *testing.T) {
	_, _, good := Songs.Judgement.windows()
	for si, s := range Songs.Songs {
		timing := Songs.Tracks[si].Timing
		for _, c := range Songs.Tracks[si].Charts {
			last := [Lanes]float64{}
			seen := [Lanes]bool{}
			for i, n := range c.Notes {
				if at := timing.Time(n.Beat); at < approach-leadIn {
					t.Errorf("%s/%s: note %d at %v falls in before the playfield shows it", s.ID, c.ID, i+1, at)
				}
				if seen[n.Lane] {
					if gap := timing.Time(n.Beat) - timing.Time(last[n.Lane]); gap <= 2*good {
						t.Errorf("%s/%s: note %d is %v after the last note of lane %d, at most twice the good window", s.ID, c.ID, i+1, gap, n.Lane)
					}
				}
				last[n.Lane], seen[n.Lane] = n.Beat, true
			}
		}
	}
}

// validSongs is a small songs file every case of TestParseSongsRefuses breaks one way.
const validSongs = `version: 1
judgement:
  perfectMs: 45
  greatMs: 90
  goodMs: 135
energy:
  start: 60
  perfect: 2
  great: 1
  good: 0
  miss: -15
songs:
  - id: one
    title: One
    music: placeholder:music_loop
    beatMap: one.beatmap.yaml
    lengthBeats: 16
    charts:
      - one-easy.chart.yaml
`

// validChart is the chart validSongs names, which every case of TestLoadSongsRefusesAChartTheSongCannotPlay breaks one way.
const validChart = rhythm.ChartSchemaComment + `
version: 1
beatMap: one.beatmap.yaml
id: easy
name: Easy
level: 1
notes:
  - {beat: 4, lane: 0}
  - {beat: 4, lane: 3}
  - {beat: 5.5, lane: 1}
`

// validBeatMap is the beat map validSongs and validChart name: 120 beats a minute, so beat 4 plays at 2s.
var validBeatMap = []byte("version: 1\ntempos:\n  - beat: 0\n    bpm: 120\n")

// songFS returns the songs/ directory validSongs names, with chart as its chart and its music in one.wav.
func songFS(chart string) fstest.MapFS {
	return fstest.MapFS{
		"one.beatmap.yaml":    {Data: validBeatMap},
		"one.wav":             {Data: []byte("RIFF")},
		"one-easy.chart.yaml": {Data: []byte(chart)},
	}
}

func TestParseSongsReadsAndWritesAFile(t *testing.T) {
	f, err := ParseSongs([]byte(validSongs))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Songs[0].Charts; !reflect.DeepEqual(got, []string{"one-easy.chart.yaml"}) {
		t.Fatalf("charts %q", got)
	}
	out, err := EncodeSongs(f)
	if err != nil || string(out) != validSongs {
		t.Fatalf("encoded (%v):\n%s\nwant:\n%s", err, out, validSongs)
	}
}

func TestParseSongsRefuses(t *testing.T) {
	cases := []struct {
		name, old, new, want string
	}{
		{"an unknown field", "  title: One\n", "  title: One\n    tempo: 120\n", "field tempo not found"},
		{"another version", "version: 1", "version: 2", "version 2, want 1"},
		{"a fractional version", "version: 1", "version: 1.5", "version \"1.5\" is not a whole number"},
		{"a fractional window", "goodMs: 135", "goodMs: 135.5", "goodMs \"135.5\" is not a whole number"},
		{"no charts", "    charts:\n      - one-easy.chart.yaml\n", "    charts: []\n", "no charts"},
		{"a chart by another name", "- one-easy.chart.yaml", "- one-easy.yaml", "chart \"one-easy.yaml\""},
		{"a chart in a directory", "- one-easy.chart.yaml", "- charts/one-easy.chart.yaml", "chart \"charts/one-easy.chart.yaml\""},
		{"a chart listed twice", "- one-easy.chart.yaml\n", "- one-easy.chart.yaml\n      - one-easy.chart.yaml\n", "listed twice"},
		{"windows out of order", "greatMs: 90", "greatMs: 30", "must grow"},
		{"a window too wide", "goodMs: 135", "goodMs: 900", "must grow"},
		{"a miss that costs nothing", "miss: -15", "miss: 0", "energy for a miss 0"},
		{"no energy to start", "start: 60", "start: 0", "energy start 0"},
		{"a bad song id", "id: one", "id: One", "id \"One\""},
		{"a song with no title", "title: One", "title: \"\"", "no title"},
		{"music in a directory", "music: placeholder:music_loop", "music: ../music.wav", "music \"../music.wav\""},
		{"a beat map by another name", "beatMap: one.beatmap.yaml", "beatMap: one.yaml", "beatMap \"one.yaml\""},
		{"no length", "lengthBeats: 16", "lengthBeats: 0", "lengthBeats 0"},
		{"an alias", "  - id: one\n", "  - &song\n    id: one\n", "anchors and aliases"},
		{"a second document", "", "---\nversion: 1\n", "more than one document"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			text := validSongs + c.new
			if c.old != "" {
				if !strings.Contains(validSongs, c.old) {
					t.Fatalf("the file has no %q", c.old)
				}
				text = strings.Replace(validSongs, c.old, c.new, 1)
			}
			_, err := ParseSongs([]byte(text))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want one saying %q", err, c.want)
			}
		})
	}
	if _, err := ParseSongs(nil); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("an empty file: %v", err)
	}
}

func TestLoadSongsReadsTheFilesASongNames(t *testing.T) {
	songs := []byte(strings.Replace(validSongs, "placeholder:music_loop", "one.wav", 1))
	lib, err := LoadSongs(songs, songFS(validChart))
	if err != nil {
		t.Fatal(err)
	}
	if got := lib.Tracks[0].Timing.Time(4).String(); got != "2s" || string(lib.Tracks[0].Music.Data) != "RIFF" {
		t.Fatalf("beat 4 at %s, music %q", got, lib.Tracks[0].Music.Data)
	}
	want := []rhythm.Note{{Beat: 4, Lane: 0}, {Beat: 4, Lane: 3}, {Beat: 5.5, Lane: 1}}
	if got := lib.Tracks[0].Charts; len(got) != 1 || got[0].ID != "easy" || !reflect.DeepEqual(got[0].Notes, want) {
		t.Fatalf("charts %+v, want the easy chart with notes %+v", got, want)
	}
	for name, files := range map[string]fstest.MapFS{
		"no beat map":    {"one.wav": {Data: []byte("RIFF")}, "one-easy.chart.yaml": {Data: []byte(validChart)}},
		"no music":       {"one.beatmap.yaml": {Data: validBeatMap}, "one-easy.chart.yaml": {Data: []byte(validChart)}},
		"no chart":       {"one.beatmap.yaml": {Data: validBeatMap}, "one.wav": {Data: []byte("RIFF")}},
		"a bad beat map": {"one.beatmap.yaml": {Data: []byte("version: 1\ntempos: []\n")}, "one.wav": {Data: []byte("RIFF")}, "one-easy.chart.yaml": {Data: []byte(validChart)}},
	} {
		if _, err := LoadSongs(songs, files); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
	if _, err := LoadSongs([]byte(strings.Replace(validSongs, "music_loop", "no_such_sound", 1)), songFS(validChart)); err == nil {
		t.Error("a placeholder sound the pack lacks loaded")
	}
}

// TestLoadSongsRefusesAChartTheSongCannotPlay checks each way a chart that rhythm.ParseChart reads may still not fit the song or this game, and that the error points at the chart file's line.
func TestLoadSongsRefusesAChartTheSongCannotPlay(t *testing.T) {
	cases := []struct {
		name, old, new, want string
	}{
		{"another beat map", "beatMap: one.beatmap.yaml", "beatMap: two.beatmap.yaml", "songs/one-easy.chart.yaml:3:"},
		{"a lane past the last", "{beat: 4, lane: 3}", "{beat: 4, lane: 4}", "songs/one-easy.chart.yaml:9:"},
		{"a note at the end", "{beat: 5.5, lane: 1}", "{beat: 16, lane: 1}", "songs/one-easy.chart.yaml:10:"},
		{"a hold note", "{beat: 5.5, lane: 1}", "{beat: 5.5, lane: 1, length: 2}", "hold note"},
		{"a malformed chart", "level: 1", "level: 0", "songs/one-easy.chart.yaml:6:"},
		{"notes out of order", "{beat: 5.5, lane: 1}", "{beat: 3, lane: 1}", "does not come after"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if !strings.Contains(validChart, c.old) {
				t.Fatalf("the chart has no %q", c.old)
			}
			_, err := LoadSongs([]byte(validSongs), songFS(strings.Replace(validChart, c.old, c.new, 1)))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want one saying %q", err, c.want)
			}
		})
	}
	t.Run("two charts with one id", func(t *testing.T) {
		files := songFS(validChart)
		files["one-hard.chart.yaml"] = &fstest.MapFile{Data: []byte(validChart)}
		songs := strings.Replace(validSongs, "      - one-easy.chart.yaml\n", "      - one-easy.chart.yaml\n      - one-hard.chart.yaml\n", 1)
		_, err := LoadSongs([]byte(songs), files)
		if err == nil || !strings.Contains(err.Error(), `both have the id "easy"`) {
			t.Fatalf("err = %v", err)
		}
	})
}

// FuzzParseSongs checks that whatever ParseSongs accepts encodes to text that reads back the same and encodes the same again.
func FuzzParseSongs(f *testing.F) {
	f.Add([]byte(validSongs))
	f.Add(songsYAML)
	f.Add([]byte("version: 1\nsongs: []\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		s, err := ParseSongs(data)
		if err != nil {
			return
		}
		out, err := EncodeSongs(s)
		if err != nil {
			t.Fatalf("a parsed file does not encode: %v", err)
		}
		back, err := ParseSongs(out)
		if err != nil {
			t.Fatalf("the encoded file does not parse: %v\n%s", err, out)
		}
		again, err := EncodeSongs(back)
		if err != nil || !bytes.Equal(again, out) {
			t.Fatalf("encoding is not stable (%v):\n%s\nthen:\n%s", err, out, again)
		}
		if !reflect.DeepEqual(back, s) {
			t.Fatalf("round trip changed the file: %+v, then %+v", s, back)
		}
	})
}
