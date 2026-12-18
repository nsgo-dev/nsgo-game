package assets_test

import (
	"bytes"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

func TestGroupsRoundTrip(t *testing.T) {
	data := []byte(assets.GroupsSchemaComment + "\nversion: 1\ngroups:\n  - name: shared\n    include: [ui/**/*.png, sounds/click.wav]\n    exclude: [ui/debug/**]\n    labels: [common, menu]\n")
	// A manifest written by hand without the schema line loads the same and gains the line when saved.
	if f, err := assets.ParseGroups(bytes.TrimPrefix(data, []byte(assets.GroupsSchemaComment+"\n"))); err != nil {
		t.Fatal(err)
	} else if got, err := assets.EncodeGroups(f); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("encode without schema line = %q, %v; want %q", got, err, data)
	}
	f, err := assets.ParseGroups(data)
	if err != nil {
		t.Fatal(err)
	}
	got, err := assets.EncodeGroups(f)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("round trip changed bytes:\n%s", got)
	}
}

func TestGroupsRefuseInvalidFields(t *testing.T) {
	tests := []struct{ name, data, field string }{
		{"unknown field", "version: 1\ngroups:\n  - name: ui\n    include: [ui/**]\n    nope: true\n", "groups[0].nope"},
		{"duplicate name", "version: 1\ngroups:\n  - name: ui\n    include: [ui/**]\n  - name: ui\n    include: [other/**]\n", "groups[1].name"},
		{"malformed glob", "version: 1\ngroups:\n  - name: ui\n    include: ['[']\n", "groups[0].include[0]"},
		{"absolute glob", "version: 1\ngroups:\n  - name: ui\n    include: ['/tmp/**']\n", "groups[0].include[0]"},
		{"parent glob", "version: 1\ngroups:\n  - name: ui\n    include: [ui/**]\n    exclude: ['../secret/*']\n", "groups[0].exclude[0]"},
		{"parent glob after a folder", "version: 1\ngroups:\n  - name: ui\n    include: ['ui/../../x']\n", "groups[0].include[0]"},
		{"current folder glob", "version: 1\ngroups:\n  - name: ui\n    include: ['./ui/*']\n", "groups[0].include[0]"},
		{"repeated slash glob", "version: 1\ngroups:\n  - name: ui\n    include: ['ui//*.png']\n", "groups[0].include[0]"},
		{"trailing slash glob", "version: 1\ngroups:\n  - name: ui\n    include: ['ui/']\n", "groups[0].include[0]"},
		{"drive letter glob", "version: 1\ngroups:\n  - name: ui\n    include: ['C:/assets/*']\n", "groups[0].include[0]"},
		{"UNC glob", "version: 1\ngroups:\n  - name: ui\n    include: ['\\\\server\\share\\*']\n", "groups[0].include[0]"},
		{"malformed glob after a mismatch", "version: 1\ngroups:\n  - name: ui\n    include: ['ui/*/[']\n", "groups[0].include[0]"},
		{"padded name", "version: 1\ngroups:\n  - name: ' ui'\n    include: [ui/**]\n", "groups[0].name"},
		{"padded label", "version: 1\ngroups:\n  - name: ui\n    include: [ui/**]\n    labels: ['menu ']\n", "groups[0].labels[0]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := assets.ParseGroups([]byte(tt.data))
			e, ok := loaderr.As(err)
			field := ""
			if ok {
				field = e.Field
			}
			if !ok || field != tt.field {
				t.Fatalf("field = %q (%v), want %q", field, err, tt.field)
			}
		})
	}
}

func TestGroupsShareLabelsAcrossGroups(t *testing.T) {
	data := []byte("version: 1\ngroups:\n  - name: ui\n    include: [ui/**]\n    labels: [menu]\n  - name: sfx\n    include: [sfx/*.wav]\n    labels: [menu]\n")
	if _, err := assets.ParseGroups(data); err != nil {
		t.Fatalf("groups sharing a label: %v", err)
	}
}
