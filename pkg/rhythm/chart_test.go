package rhythm_test

import (
	"bytes"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/rhythm"
)

// sampleChart is a small chart every case of TestChartRefusesInvalidFiles breaks one way.
const sampleChart = rhythm.ChartSchemaComment + `
version: 1
beatMap: one.beatmap.yaml
id: easy
name: Easy
level: 1
notes:
  - {beat: 4, lane: 0}
  - {beat: 4, lane: 3}
  - {beat: 5.5, lane: 1, length: 2}
  - {beat: 7.5, lane: 1}
`

func TestChartRoundTripIsLossless(t *testing.T) {
	c, err := rhythm.ParseChart([]byte(sampleChart))
	if err != nil {
		t.Fatal(err)
	}
	want := []rhythm.Note{{Beat: 4, Lane: 0}, {Beat: 4, Lane: 3}, {Beat: 5.5, Lane: 1, Length: 2}, {Beat: 7.5, Lane: 1}}
	if c.BeatMap != "one.beatmap.yaml" || c.ID != "easy" || c.Name != "Easy" || c.Level != 1 || !reflect.DeepEqual(c.Notes, want) {
		t.Fatalf("parsed %+v", c)
	}
	out, err := rhythm.EncodeChart(c)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != sampleChart {
		t.Fatalf("encode changed the file:\n%s\nwant:\n%s", out, sampleChart)
	}
}

// TestChartWrittenByAToolLoads builds a chart in code, as a generator such as an onset detector would, and checks the text it encodes to parses back to the same chart.
func TestChartWrittenByAToolLoads(t *testing.T) {
	c := &rhythm.Chart{Version: rhythm.ChartVersion, BeatMap: "maps/song.beatmap.yaml", ID: "auto", Name: "Auto: 7/8", Level: 3}
	for i := range 32 {
		c.Notes = append(c.Notes, rhythm.Note{Beat: float64(i) * 0.75, Lane: i % 4})
	}
	out, err := rhythm.EncodeChart(c)
	if err != nil {
		t.Fatal(err)
	}
	back, err := rhythm.ParseChart(out)
	if err != nil || !reflect.DeepEqual(back, c) {
		t.Fatalf("round trip gave %+v, %v from:\n%s", back, err, out)
	}
	if !strings.Contains(string(out), "\n  - {beat: 0.75, lane: 1}\n") {
		t.Fatalf("notes are not written a note to a line:\n%s", out)
	}
}

func TestChartNormalizesNegativeZero(t *testing.T) {
	c := &rhythm.Chart{Version: 1, BeatMap: "a.beatmap.yaml", ID: "a", Name: "A", Level: 1, Notes: []rhythm.Note{{Beat: math.Copysign(0, -1), Lane: 0}}}
	out, err := rhythm.EncodeChart(c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "{beat: 0, lane: 0}") {
		t.Fatalf("negative zero written as:\n%s", out)
	}
}

func TestChartRefusesInvalidFiles(t *testing.T) {
	cases := []struct {
		name, old, new, field string
	}{
		{"an unknown field", "level: 1\n", "level: 1\nbpm: 120\n", ""},
		{"an unknown note field", "{beat: 4, lane: 0}", "{beat: 4, lane: 0, color: red}", ""},
		{"another version", "version: 1", "version: 2", "version"},
		{"a fractional version", "version: 1", "version: 1.5", "version"},
		{"a fractional level", "level: 1", "level: 1.5", "level"},
		{"a fractional lane", "lane: 3}", "lane: 2.5}", "notes[1].lane"},
		{"no beat map", "beatMap: one.beatmap.yaml\n", "", "beatMap"},
		{"a beat map outside the directory", "beatMap: one.beatmap.yaml", "beatMap: ../one.beatmap.yaml", "beatMap"},
		{"an absolute beat map", "beatMap: one.beatmap.yaml", "beatMap: /one.beatmap.yaml", "beatMap"},
		{"a backslash beat map", "beatMap: one.beatmap.yaml", `beatMap: 'maps\one.beatmap.yaml'`, "beatMap"},
		{"a bad id", "id: easy", "id: Easy", "id"},
		{"no name", "name: Easy", "name: ' '", "name"},
		{"a level too low", "level: 1", "level: 0", "level"},
		{"a level too high", "level: 1", "level: 100", "level"},
		{"no notes", "notes:\n  - {beat: 4, lane: 0}\n  - {beat: 4, lane: 3}\n  - {beat: 5.5, lane: 1, length: 2}\n  - {beat: 7.5, lane: 1}\n", "notes: []\n", "notes"},
		{"a negative beat", "{beat: 4, lane: 0}", "{beat: -1, lane: 0}", "notes[0].beat"},
		{"a beat at no number", "{beat: 4, lane: 0}", "{beat: .nan, lane: 0}", "notes[0].beat"},
		{"a beat past the last", "{beat: 7.5, lane: 1}", "{beat: 1000001, lane: 1}", "notes[3].beat"},
		{"a negative lane", "{beat: 4, lane: 0}", "{beat: 4, lane: -1}", "notes[0].lane"},
		{"a lane past the last", "lane: 3}", "lane: 128}", "notes[1].lane"},
		{"a negative length", "length: 2}", "length: -2}", "notes[2].length"},
		{"an endless hold", "length: 2}", "length: .inf}", "notes[2].length"},
		{"notes out of order", "{beat: 5.5, lane: 1, length: 2}", "{beat: 3, lane: 1, length: 2}", "notes[2].beat"},
		{"two notes in one place", "{beat: 4, lane: 3}", "{beat: 4, lane: 0}", "notes[1].beat"},
		{"lanes out of order at a beat", "{beat: 4, lane: 3}\n  - {beat: 5.5", "{beat: 4, lane: 3}\n  - {beat: 4, lane: 2}\n  - {beat: 5.5", "notes[2].beat"},
		{"a note inside a hold", "{beat: 7.5, lane: 1}", "{beat: 7, lane: 1}", "notes[3].beat"},
		{"an alias", "name: Easy", "name: &n Easy", ""},
		{"a second document", "", "---\nversion: 1\n", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			text := sampleChart + c.new
			if c.old != "" {
				if !strings.Contains(sampleChart, c.old) {
					t.Fatalf("the chart has no %q", c.old)
				}
				text = strings.Replace(sampleChart, c.old, c.new, 1)
			}
			_, err := rhythm.ParseChart([]byte(text))
			if err == nil {
				t.Fatalf("parsed:\n%s", text)
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("err %v is not a load error", err)
			}
			if c.field != "" && le.Field != c.field {
				t.Fatalf("err %v names field %q, want %q", err, le.Field, c.field)
			}
		})
	}
	if _, err := rhythm.ParseChart([]byte(" \n")); err == nil {
		t.Fatal("an empty chart parsed")
	}
}

func TestChartBeatMapMayBeInASubdirectory(t *testing.T) {
	c, err := rhythm.ParseChart([]byte(strings.Replace(sampleChart, "beatMap: one.beatmap.yaml", "beatMap: maps/one.beatmap.yaml", 1)))
	if err != nil || c.BeatMap != "maps/one.beatmap.yaml" {
		t.Fatalf("got %+v, %v", c, err)
	}
}

func TestChartValidatePlay(t *testing.T) {
	c, err := rhythm.ParseChart([]byte(sampleChart))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ValidatePlay(4, 8); err != nil {
		t.Fatalf("a chart that fits refused: %v", err)
	}
	if err := c.ValidatePlay(4, 7.5000001); err != nil {
		t.Fatalf("a hold ending before the end refused: %v", err)
	}
	cases := []struct {
		name    string
		lanes   int
		end     float64
		field   string
		problem string
	}{
		{"a lane past the game's last", 3, 8, "notes[1].lane", "lane 3 is not within 0 to 2"},
		{"a note at the end", 4, 7.5, "notes[3].beat", "is not before the song's end"},
		{"a hold past the end", 4, 7, "notes[2].length", "the hold ends at beat 7.5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := c.ValidatePlay(tc.lanes, tc.end)
			le, ok := loaderr.As(err)
			if !ok || le.Field != tc.field || !strings.Contains(err.Error(), tc.problem) {
				t.Fatalf("err = %v, want field %s saying %q", err, tc.field, tc.problem)
			}
			located := loaderr.Locate(err, "easy.chart.yaml", []byte(sampleChart), "")
			if le, _ := loaderr.As(located); le.Line == 0 {
				t.Fatalf("%v is not located in the chart", located)
			}
		})
	}
	for _, bad := range []struct {
		lanes int
		end   float64
	}{{0, 8}, {rhythm.MaxLanes + 1, 8}, {4, 0}, {4, math.NaN()}, {4, rhythm.MaxBeat + 1}} {
		if err := c.ValidatePlay(bad.lanes, bad.end); err == nil {
			t.Errorf("ValidatePlay(%d, %v) accepted", bad.lanes, bad.end)
		}
	}
	invalid := *c
	invalid.Level = 0
	if err := invalid.ValidatePlay(4, 8); err == nil {
		t.Error("ValidatePlay accepted a chart Validate refuses")
	}
}

func TestEncodeChartRefusesAnInvalidChart(t *testing.T) {
	if _, err := rhythm.EncodeChart(nil); err == nil {
		t.Error("encoded a nil chart")
	}
	if _, err := rhythm.EncodeChart(&rhythm.Chart{Version: 1, BeatMap: "a.beatmap.yaml", ID: "a", Name: "A", Level: 1}); err == nil {
		t.Error("encoded a chart with no notes")
	}
}

func TestParseChartLocatesErrors(t *testing.T) {
	data := []byte("version: 1\nbeatMap: a.beatmap.yaml\nid: a\nname: A\nlevel: 1\nnotes:\n  - {beat: 2, lane: 0}\n  - {beat: 1, lane: 0}\n")
	_, err := rhythm.ParseChart(data)
	loaderrtest.ExpectField(t, err, "", data, "notes[1].beat")
}

// FuzzParseChart checks that whatever ParseChart accepts encodes to text that reads back the same and encodes the same again.
func FuzzParseChart(f *testing.F) {
	f.Add([]byte(sampleChart))
	f.Add([]byte("version: 1\nbeatMap: a\nid: a\nname: A\nlevel: 1\nnotes: [{beat: 0, lane: 0, length: 1}, {beat: 1, lane: 0}]\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := rhythm.ParseChart(data)
		if err != nil {
			return
		}
		out, err := rhythm.EncodeChart(c)
		if err != nil {
			t.Fatalf("a parsed chart does not encode: %v", err)
		}
		back, err := rhythm.ParseChart(out)
		if err != nil {
			t.Fatalf("the encoded chart does not parse: %v\n%s", err, out)
		}
		again, err := rhythm.EncodeChart(back)
		if err != nil || !bytes.Equal(again, out) {
			t.Fatalf("encoding is not stable (%v):\n%s\nthen:\n%s", err, out, again)
		}
		if !reflect.DeepEqual(back, c) {
			t.Fatalf("round trip changed the chart: %+v, then %+v", c, back)
		}
	})
}
