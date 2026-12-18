package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
)

// TestContentLoads checks that every data file loads and that the files agree with each other and the map.
func TestContentLoads(t *testing.T) {
	if _, err := loadContent(); err != nil {
		t.Fatal(err)
	}
}

// TestDataFilesAreCanonical checks that each YAML data file is in the form the game writes it, so that loading and saving one, as the editor and tools do, changes nothing.
func TestDataFilesAreCanonical(t *testing.T) {
	reencode := func(v any) func([]byte) ([]byte, error) {
		return func(b []byte) ([]byte, error) {
			if err := decodeData(b, v); err != nil {
				return nil, err
			}
			return encodeData(v)
		}
	}
	for name, encode := range map[string]func([]byte) ([]byte, error){
		calendarFile:  reencode(&Calendar{}),
		cropsFile:     reencode(&CropsFile{}),
		recipesFile:   reencode(&RecipesFile{}),
		schedulesFile: reencode(&SchedulesFile{}),
		itemsFile: func(b []byte) ([]byte, error) {
			c, err := inventory.Parse(b)
			if err != nil {
				return nil, err
			}
			return c.Encode()
		},
	} {
		data, err := dataFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := encode(data)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !bytes.Equal(got, data) {
			t.Errorf("%s is not canonical; want:\n%s", name, got)
		}
	}
}

// TestDataFilesRefuseMistakes checks that the parsers refuse unknown fields, bad times and maps that do not add up, naming what is wrong.
func TestDataFilesRefuseMistakes(t *testing.T) {
	for _, tc := range []struct {
		name, data, want string
		parse            func([]byte) error
	}{
		{"unknown calendar field", "version: 1\nsecondsPerHour: 35\nwakeHour: 6\npassOutHour: 2\ndaysPerSeason: 28\nseasons: [{id: spring, name: Spring}]\nweather: rain\n", "field weather not found", func(b []byte) error { _, err := parseCalendar(b); return err }},
		{"newer calendar", "version: 2\nsecondsPerHour: 35\nwakeHour: 6\npassOutHour: 2\ndaysPerSeason: 28\nseasons: [{id: spring, name: Spring}]\n", "unsupported version 2", func(b []byte) error { _, err := parseCalendar(b); return err }},
		{"same wake and pass-out hour", "version: 1\nsecondsPerHour: 35\nwakeHour: 6\npassOutHour: 6\ndaysPerSeason: 28\nseasons: [{id: spring, name: Spring}]\n", "passOutHour must differ", func(b []byte) error { _, err := parseCalendar(b); return err }},
		{"bad time", "version: 1\npeople: [{id: a, name: A, schedule: [{at: '25:00', cell: [1, 1]}]}]\n", `time "25:00" is not HH:MM`, func(b []byte) error { return decodeData(b, &SchedulesFile{}) }},
		{"second document", "version: 1\ncrops: []\n---\nversion: 1\n", "unexpected second YAML document", func(b []byte) error { return decodeData(b, &CropsFile{}) }},
	} {
		err := tc.parse([]byte(tc.data))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want one containing %q", tc.name, err, tc.want)
		}
	}
}

// TestTouchLayoutLoads checks controls.touch.yaml and that its buttons drive the input map's actions.
func TestTouchLayoutLoads(t *testing.T) {
	l, err := input.ParseTouchLayout(touchLayoutYAML)
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]bool{}
	for _, a := range Project.Input.Actions {
		actions[a.Name] = true
	}
	for _, c := range l.Controls {
		if c.Action != "" && !actions[c.Action] {
			t.Errorf("touch control %s drives %q, which game.yaml does not declare", c.ID, c.Action)
		}
	}
}
