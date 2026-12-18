package gamewidget

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

func TestCreditsFileRoundTripKeepsAuthoredOrder(t *testing.T) {
	input := CreditsFile{
		Title: "Cave Run", AppVersion: "1.2.3", Build: "42",
		Team: []CreditPerson{{Name: "A", Role: "Design"}},
		Entries: []CreditEntry{
			{Name: "z-lib", Author: "Zoe", License: "MIT", Source: "https://example.com/z", Notice: "Copyright 2026 Zoe\nPermission is hereby granted."},
			{Name: "a-lib", Author: "A"},
		},
	}
	raw, err := MarshalCreditsFile(input)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.HasPrefix(text, CreditsSchemaComment+"\nversion: 1\n") {
		t.Fatalf("missing schema comment or version:\n%s", text)
	}
	if !strings.Contains(text, "\nentries:\n  - name: z-lib\n") {
		t.Fatalf("entries are not 2-space indented in authored order:\n%s", text)
	}
	got, err := ParseCreditsFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != input.Title || got.AppVersion != input.AppVersion || got.Entries[0].Name != "z-lib" || got.Entries[0].Source != input.Entries[0].Source || got.Entries[0].Notice != input.Entries[0].Notice || got.Team[0].Role != "Design" {
		t.Fatalf("round trip = %+v", got)
	}
	again, err := MarshalCreditsFile(got)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again, raw) {
		t.Fatalf("load and save changed the file:\n%s\nwant:\n%s", again, raw)
	}
	if sorted := got.Credits().Sorted(); sorted[0].Name != "a-lib" {
		t.Fatalf("Credits().Sorted() = %+v", sorted)
	}
}

func TestParseCreditsFileRefusesInvalidDocuments(t *testing.T) {
	cases := map[string]struct {
		doc   string
		field string
	}{
		"unknown field":   {"version: 1\ntitle: Game\nappVersion: \"1\"\nextra: true\n", "extra"},
		"trailing doc":    {"version: 1\ntitle: Game\nappVersion: \"1\"\n---\nversion: 1\ntitle: Other\nappVersion: \"1\"\n", ""},
		"missing version": {"title: Game\nappVersion: \"1\"\n", "version"},
		"future version":  {"version: 2\ntitle: Game\nappVersion: \"1\"\n", "version"},
		"missing title":   {"version: 1\nappVersion: \"1\"\n", "title"},
		"missing app":     {"version: 1\ntitle: Game\n", "appVersion"},
		"unnamed member":  {"version: 1\ntitle: Game\nappVersion: \"1\"\nteam:\n  - role: Art\n", "team[0].name"},
		"unnamed entry":   {"version: 1\ntitle: Game\nappVersion: \"1\"\nentries:\n  - license: MIT\n", "entries[0].name"},
		"empty":           {"", ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ParseCreditsFile([]byte(c.doc))
			if err == nil {
				t.Fatal("accepted")
			}
			e, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("error %T is not *loaderr.Error: %v", err, err)
			}
			if e.Fix == "" {
				t.Fatalf("no fix: %v", err)
			}
			if c.field != "" && !strings.Contains(err.Error(), c.field) {
				t.Fatalf("error does not name %s: %v", c.field, err)
			}
		})
	}
}

func TestMarshalCreditsFileRequiresMetadata(t *testing.T) {
	if _, err := MarshalCreditsFile(CreditsFile{Title: "Game"}); err == nil {
		t.Fatal("incomplete credits accepted")
	}
	if _, err := MarshalCreditsFile(CreditsFile{Version: 2, Title: "Game", AppVersion: "1"}); err == nil {
		t.Fatal("unsupported version accepted")
	}
}
