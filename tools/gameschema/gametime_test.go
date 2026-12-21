package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametime"
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
)

func TestGametimeSchemasValidateFixturesAndRejectInvalid(t *testing.T) {
	t.Run("calendar", func(t *testing.T) {
		s := schemaAt(t, gametime.CalendarSchemaURL)
		if s.Schema != jsonschema.Draft07 || s.ID != gametime.CalendarSchemaURL {
			t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
		}
		fixture, err := os.ReadFile(filepath.Join(root, "pkg", "gametime", "testdata", "calendar.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ValidateYAML(fixture); err != nil {
			t.Fatalf("calendar schema rejected canonical fixture: %v", err)
		}
		for _, tc := range []struct {
			name string
			src  string
			want string
		}{
			{"wrong version", "version: 2\nrealPerGameMinute: 10s\n", "version"},
			{"unknown key", "version: 1\nrealPerGameMinute: 10s\nextra: true\n", "extra"},
			{"missing realPerGameMinute", "version: 1\n", "realPerGameMinute"},
			{"zero season days", "version: 1\nrealPerGameMinute: 10s\nseasons:\n  - name: spring\n    days: 0\n", "days"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := s.ValidateYAML([]byte(tc.src))
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("ValidateYAML(%s) = %v, want error mentioning %q", tc.name, err, tc.want)
				}
			})
		}
	})

	t.Run("schedules", func(t *testing.T) {
		s := schemaAt(t, gametime.ScheduleSchemaURL)
		if s.Schema != jsonschema.Draft07 || s.ID != gametime.ScheduleSchemaURL {
			t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
		}
		fixture, err := os.ReadFile(filepath.Join(root, "pkg", "gametime", "testdata", "schedules.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ValidateYAML(fixture); err != nil {
			t.Fatalf("schedules schema rejected canonical fixture: %v", err)
		}
		for _, tc := range []struct {
			name string
			src  string
			want string
		}{
			{"wrong version", "version: 2\n", "version"},
			{"unknown key", "version: 1\nbonus: 1\n", "bonus"},
			{"missing place", "version: 1\nactors:\n  - actor: baker\n    entries:\n      - at: \"08:00\"\n", "place"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := s.ValidateYAML([]byte(tc.src))
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("ValidateYAML(%s) = %v, want error mentioning %q", tc.name, err, tc.want)
				}
			})
		}
	})

	t.Run("daynight", func(t *testing.T) {
		s := schemaAt(t, gametime.DayNightSchemaURL)
		if s.Schema != jsonschema.Draft07 || s.ID != gametime.DayNightSchemaURL {
			t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
		}
		for _, name := range []string{"daynight.yaml", "daynight_environment.yaml"} {
			fixture, err := os.ReadFile(filepath.Join(root, "pkg", "gametime", "testdata", name))
			if err != nil {
				t.Fatal(err)
			}
			if err := s.ValidateYAML(fixture); err != nil {
				t.Fatalf("daynight schema rejected canonical fixture %s: %v", name, err)
			}
		}
		for _, tc := range []struct {
			name string
			src  string
			want string
		}{
			{"wrong version", "version: 2\nstops: []\n", "version"},
			{"unknown key", "version: 1\nstops: []\nextra: true\n", "extra"},
			{"negative intensity", "version: 1\nstops:\n  - hour: 12\n    ambient: '#ffffff00'\n    sunDirection: [0, -1, 0]\n    intensity: -1\n", "intensity"},
			{"negative fogDensity", "version: 1\nstops:\n  - hour: 12\n    ambient: '#ffffff00'\n    sunDirection: [0, -1, 0]\n    intensity: 1\n    fogDensity: -0.1\n", "fogDensity"},
			{"negative exposure", "version: 1\nstops:\n  - hour: 12\n    ambient: '#ffffff00'\n    sunDirection: [0, -1, 0]\n    intensity: 1\n    exposure: -1\n", "exposure"},
			{"unknown stop key", "version: 1\nstops:\n  - hour: 12\n    ambient: '#ffffff00'\n    sunDirection: [0, -1, 0]\n    intensity: 1\n    moonPhase: 0.5\n", "moonPhase"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := s.ValidateYAML([]byte(tc.src))
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("ValidateYAML(%s) = %v, want error mentioning %q", tc.name, err, tc.want)
				}
			})
		}
	})
}
