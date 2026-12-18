package skills_test

import (
	"bytes"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/skills"
)

// Files and ReadFile define the versioned skill resource inventory consumed by both MCP servers.
func TestEmbeddedSkillInventoryIsCanonical(t *testing.T) {
	files := skills.Files()
	if len(files) == 0 {
		t.Fatal("skills.Files() is empty")
	}
	if !slices.IsSorted(files) {
		t.Fatalf("skills.Files() is not lexical: %v", files)
	}
	if slices.Contains(files, "") || slices.Contains(files, ".") {
		t.Fatalf("skills.Files() contains a directory path: %v", files)
	}
	if len(slices.Compact(slices.Clone(files))) != len(files) {
		t.Fatalf("skills.Files() contains duplicate paths: %v", files)
	}
	for _, rel := range files {
		// io/fs paths always use slash separators, including on Windows.
		// filepath.Clean would turn nested paths into backslash-separated
		// strings there and reject every reference file.
		if path.IsAbs(rel) || path.Clean(rel) != rel || strings.ContainsRune(rel, '\\') {
			t.Errorf("skill path %q is not a clean relative path", rel)
		}
		data, err := skills.ReadFile(rel)
		if err != nil {
			t.Errorf("ReadFile(%q): %v", rel, err)
			continue
		}
		if len(data) == 0 {
			t.Errorf("ReadFile(%q) is empty", rel)
		}
	}
}

func TestEmbeddedSkillInventoryUsesSlashSeparatedPaths(t *testing.T) {
	for _, rel := range []string{
		"SKILL.md",
		"references/cli-and-formats.md",
		"references/gates.md",
		"references/mcp-tools.md",
		"references/packages.md",
	} {
		if path.IsAbs(rel) || path.Clean(rel) != rel || strings.ContainsRune(rel, '\\') {
			t.Fatalf("test fixture path %q is not an io/fs path", rel)
		}
		if data, err := skills.ReadFile(rel); err != nil {
			t.Fatalf("ReadFile(%q): %v", rel, err)
		} else if len(data) == 0 {
			t.Fatalf("ReadFile(%q) is empty", rel)
		}
	}
}

func TestReadFileRefusesPathsOutsideTheSkill(t *testing.T) {
	for _, rel := range []string{"", ".", "../SKILL.md", "references/../SKILL.md", "/SKILL.md", "SKILL.md\x00"} {
		if data, err := skills.ReadFile(rel); err == nil {
			t.Errorf("ReadFile(%q) returned %d bytes, want an error", rel, len(data))
		}
	}

	want, err := skills.ReadFile("SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	again, err := skills.ReadFile("SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(want, again) {
		t.Fatal("ReadFile returned different bytes for the same embedded path")
	}
}
