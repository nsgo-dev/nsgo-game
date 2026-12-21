package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/spawn"
)

func TestSpawnSchemaValidatesFixturesAndRejectsInvalid(t *testing.T) {
	s := schemaAt(t, spawn.SchemaURL)
	if s.Schema != jsonschema.Draft07 || s.ID != spawn.SchemaURL {
		t.Fatalf("$schema %q, $id %q", s.Schema, s.ID)
	}
	fixture, err := os.ReadFile(filepath.Join(root, "pkg", "spawn", "testdata", "schedule.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ValidateYAML(fixture); err != nil {
		t.Fatalf("spawn schema rejected canonical fixture: %v", err)
	}
	for _, tc := range []struct {
		name string
		src  string
		want string
	}{
		{"wrong version", "version: 2\nmaxLive: 10\n", "version"},
		{"unknown key", "version: 1\nmaxLive: 10\nbonus: 5\n", "bonus"},
		{"bad clear mode", "version: 1\nmaxLive: 10\nwaves:\n  - clear: invalid\n", "clear"},
		{"bad spawnAt kind", "version: 1\nmaxLive: 10\nwaves:\n  - groups:\n      - enemy: bat\n        count: 1\n        spawnAt:\n          kind: triangle\n", "kind"},
		{"bad spawnAt pick", "version: 1\nmaxLive: 10\nwaves:\n  - groups:\n      - enemy: bat\n        count: 1\n        spawnAt:\n          kind: point\n          names: [a, b]\n          pick: shuffle\n", "pick"},
		{"zero count", "version: 1\nmaxLive: 10\nwaves:\n  - groups:\n      - enemy: bat\n        count: 0\n", "count"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := s.ValidateYAML([]byte(tc.src))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ValidateYAML(%s) = %v, want error mentioning %q", tc.name, err, tc.want)
			}
		})
	}
}
