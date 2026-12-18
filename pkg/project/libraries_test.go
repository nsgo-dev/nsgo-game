package project_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

const librariesBase = "version: 2\nname: Clinic\nid: dev.example.clinic\nappVersion: 0.1.0\nwindow:\n  width: 960\n  height: 540\n"

func TestLibrariesRoundTripAndClone(t *testing.T) {
	src := librariesBase + "libraries:\n  - https://raw.githubusercontent.com/nsgo-dev/nsgo-game/main/library/index.yaml\n  - https://studio.example.com/library/index.yaml\n  - http://127.0.0.1:8080/index.yaml\n  - ../studio-library\n  - libraries/local/index.yaml\n"
	f, err := project.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	out, err := project.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(out, []byte(src)) {
		t.Fatalf("round trip changed the file:\n%s\nwant\n%s", out, src)
	}
	c := f.Clone()
	c.Libraries[0] = "changed"
	if f.Libraries[0] == "changed" {
		t.Fatal("Clone shares Libraries with the original")
	}
}

func TestLibrariesRefused(t *testing.T) {
	for _, c := range []struct {
		lib, want string
	}{
		{`""`, "must not be empty"},
		{"https://example.com/a b.yaml", "spaces"},
		{"http://example.com/index.yaml", "loopback"},
		{"https:///index.yaml", "with a host"},
		{"https://user:pw@example.com/index.yaml", "credentials"},
		{"https://example.com/index.yaml#top", "fragment"},
		{"ftp://example.com/index.yaml", "relative"},
		{"/srv/library", "relative"},
		{"C:/library", "relative"},
		{`'libs\studio'`, "forward slashes"},
		{"./libs", "clean form, libs"},
		{"libs/../other", "clean form, other"},
	} {
		_, err := project.Parse([]byte(librariesBase + "libraries:\n  - " + c.lib + "\n"))
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "libraries[0]") {
			t.Errorf("libraries [%s]: error %v, want one at libraries[0] holding %q", c.lib, err, c.want)
		}
	}
	_, err := project.Parse([]byte(librariesBase + "libraries:\n  - libs\n  - libs\n"))
	if err == nil || !strings.Contains(err.Error(), "listed twice") || !strings.Contains(err.Error(), "libraries[1]") {
		t.Errorf("a duplicate library: error %v", err)
	}
}
