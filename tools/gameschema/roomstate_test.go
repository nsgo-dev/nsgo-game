package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/roomstate"
)

func TestRoomStateSchemaAcceptsFixturesAndExample(t *testing.T) {
	s := schemaAt(t, roomstate.SchemaURL)

	for _, rel := range []string{
		filepath.Join("pkg", "online", "netplay", "roomstate", "testdata", "card_table.roomstate.yaml"),
		filepath.Join("examples", "cardtable", "table.roomstate.yaml"),
	} {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.ValidateYAML(data); err != nil {
			t.Errorf("%s failed roomstate.v1.json validation: %v", rel, err)
		}
	}
}

func TestRoomStateSchemaRefusesMistakes(t *testing.T) {
	s := schemaAt(t, roomstate.SchemaURL)
	for name, tc := range map[string]struct{ yaml, issue string }{
		"missing version": {"package: demo\nroot: R\nstructs: [{name: R, fields: [{name: x, type: u32}]}]\n", `/: missing required key "version"`},
		"future version":  {"version: 2\npackage: demo\nroot: R\nstructs: [{name: R, fields: [{name: x, type: u32}]}]\n", "/version: 2 is not the allowed value 1"},
		"unknown top key": {"version: 1\npackage: demo\nroot: R\nextra: 1\nstructs: [{name: R, fields: [{name: x, type: u32}]}]\n", `/extra: unknown key "extra"`},
		"bad byte order":  {"version: 1\npackage: demo\nroot: R\norder: middle\nstructs: [{name: R, fields: [{name: x, type: u32}]}]\n", `/order: "middle" is not one of "be", "le"`},
		"bad view":        {"version: 1\npackage: demo\nroot: R\nstructs: [{name: R, fields: [{name: x, type: u32, view: friends}]}]\n", `/structs/0/fields/0/view: "friends" is not one of "all", "owner", "team", "server"`},
		"negative maxLen": {"version: 1\npackage: demo\nroot: R\nstructs: [{name: R, fields: [{name: x, type: string, maxLength: -1}]}]\n", `/structs/0/fields/0/maxLength: -1 is less than the minimum 0`},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := roomstate.Parse([]byte(tc.yaml)); err == nil {
				t.Fatalf("roomstate.Parse accepted %q", tc.yaml)
			}
			err := s.ValidateYAML([]byte(tc.yaml))
			var verr *jsonschema.ValidationError
			if !errors.As(err, &verr) {
				t.Fatalf("ValidateYAML = %v, want *ValidationError", err)
			}
			if !strings.Contains(verr.Error(), tc.issue) {
				t.Fatalf("issues %q do not include %q", verr.Issues, tc.issue)
			}
		})
	}
}
