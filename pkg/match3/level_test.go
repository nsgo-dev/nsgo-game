package match3_test

import (
	"bytes"
	"os"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/match3"
)

func TestParseAndEncodeLevelRoundTrip(t *testing.T) {
	for _, path := range []string{"testdata/level.yaml", "testdata/layout.yaml"} {
		t.Run(path, func(t *testing.T) {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			lvl, err := match3.ParseLevel(raw)
			if err != nil {
				t.Fatalf("ParseLevel(%s): %v", path, err)
			}
			out, err := match3.EncodeLevel(lvl)
			if err != nil {
				t.Fatalf("EncodeLevel(%s): %v", path, err)
			}
			if !bytes.Equal(raw, out) {
				t.Fatalf("round-trip mismatch for %s:\ngot:\n%s\nwant:\n%s", path, out, raw)
			}
		})
	}
}

func TestLoadLevelFS(t *testing.T) {
	raw, err := os.ReadFile("testdata/level.yaml")
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{"levels/cavern.yaml": &fstest.MapFile{Data: raw}}
	lvl, err := match3.LoadLevelFS(fsys, "levels/cavern.yaml")
	if err != nil {
		t.Fatalf("LoadLevelFS: %v", err)
	}
	if lvl.ID != "cavern-01" || lvl.Width != 6 || lvl.Height != 6 {
		t.Fatalf("unexpected level: %+v", lvl)
	}
	if lvl.ColorID("ruby") != 1 || lvl.ColorName(1) != "ruby" || lvl.ColorID("missing") != 0 || lvl.ColorName(99) != "" {
		t.Fatalf("unexpected color mapping")
	}
}

func TestParseLevelRejections(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{"empty", "   \n"},
		{"version 0", "version: 0\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\ngoals:\n  - kind: score\n    target: 10\n"},
		{"version 2", "version: 2\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\ngoals:\n  - kind: score\n    target: 10\n"},
		{"unknown field", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\ngoals:\n  - kind: score\n    target: 10\nunknown: 1\n"},
		{"trailing document", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\ngoals:\n  - kind: score\n    target: 10\n---\nversion: 1\n"},
		{"small width", "version: 1\nwidth: 2\nheight: 3\ncolors: [a, b, c]\nmoves: 5\ngoals:\n  - kind: score\n    target: 10\n"},
		{"overflowing dimensions", "version: 1\nwidth: 9223372036854775807\nheight: 3\ncolors: [a, b, c]\nmoves: 5\ngoals:\n  - kind: score\n    target: 10\n"},
		{"too few colors", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b]\nmoves: 5\ngoals:\n  - kind: score\n    target: 10\n"},
		{"reserved color name", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, item]\nmoves: 5\ngoals:\n  - kind: score\n    target: 10\n"},
		{"no move or time limit", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\ngoals:\n  - kind: score\n    target: 10\n"},
		{"bad mask char", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\nmask: ['...', '.Z.', '...']\ngoals:\n  - kind: score\n    target: 10\n"},
		{"mask leaves too few cells", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\nmask: ['XXX', 'X.X', 'XX.']\ngoals:\n  - kind: score\n    target: 10\n"},
		{"blocker on hole", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\nmask: ['X..', '...', '...']\nblockers:\n  - x: 0\n    \"y\": 0\n    kind: crate\n    hp: 1\ngoals:\n  - kind: score\n    target: 10\n"},
		{"duplicate foreground blocker", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\nblockers:\n  - x: 1\n    \"y\": 1\n    kind: ice\n    hp: 1\n  - x: 1\n    \"y\": 1\n    kind: chain\n    hp: 1\ngoals:\n  - kind: score\n    target: 10\n"},
		{"layout piece inside crate", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\nblockers:\n  - x: 0\n    \"y\": 0\n    kind: crate\n    hp: 1\nlayout: ['a b c', 'b c a', 'c a b']\ngoals:\n  - kind: score\n    target: 10\n"},
		{"clear_jelly without jelly", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\ngoals:\n  - kind: clear_jelly\n"},
		{"clear_jelly with nonzero target", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\nblockers:\n  - x: 0\n    \"y\": 0\n    kind: jelly\n    hp: 1\ngoals:\n  - kind: clear_jelly\n    target: 1\n"},
		{"duplicate spawner column", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\nspawners:\n  - column: 0\n  - column: 0\ngoals:\n  - kind: score\n    target: 10\n"},
		{"spawner zero weight", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\nspawners:\n  - column: 0\n    weights: {a: 0}\ngoals:\n  - kind: score\n    target: 10\n"},
		{"spawner weight overflow", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\nspawners:\n  - column: 0\n    weights: {a: 9223372036854775807, b: 1}\ngoals:\n  - kind: score\n    target: 10\n"},
		{"huge width", "version: 1\nwidth: 10000\nheight: 10\ncolors: [a, b, c]\nmoves: 5\ngoals:\n  - kind: score\n    target: 10\n"},
		{"huge height", "version: 1\nwidth: 10\nheight: 10000\ncolors: [a, b, c]\nmoves: 5\ngoals:\n  - kind: score\n    target: 10\n"},
		{"duplicate score goal", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\ngoals:\n  - kind: score\n    target: 10\n  - kind: score\n    target: 20\n"},
		{"duplicate collect goal", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\ngoals:\n  - kind: collect\n    color: a\n    target: 5\n  - kind: collect\n    color: a\n    target: 10\n"},
		{"bring_down without items", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\ngoals:\n  - kind: bring_down\n    target: 1\n"},
		{"bring_down fewer items than target", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\nlayout: ['a item b', 'b c a', 'c a b']\ngoals:\n  - kind: bring_down\n    target: 2\n"},
		{"clear_blocker fewer blockers than target", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\nblockers:\n  - x: 0\n    \"y\": 0\n    kind: crate\n    hp: 1\ngoals:\n  - kind: clear_blocker\n    blocker: crate\n    target: 2\n"},
		{"no goals", "version: 1\nwidth: 3\nheight: 3\ncolors: [a, b, c]\nmoves: 5\ngoals: []\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := match3.ParseLevel([]byte(tc.yaml)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}
