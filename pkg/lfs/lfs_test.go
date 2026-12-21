package lfs

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

func TestPointer(t *testing.T) {
	p, ok := ParsePointer([]byte("version https://git-lfs.github.com/spec/v1\noid sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\nsize 12\n"))
	if !ok || p.Size != 12 {
		t.Fatal(p, ok)
	}
	if _, ok := ParsePointer([]byte("version https://git-lfs.github.com/spec/v1\noid sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\nsize 12")); !ok {
		t.Fatal("pointer without trailing newline was rejected")
	}
}

func TestPointerRejectsIncompleteOrOverflowedPointers(t *testing.T) {
	base := "version https://git-lfs.github.com/spec/v1\noid sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n"
	for _, data := range []string{
		base,
		base + "size -1\n",
		base + "size 9223372036854775808\n",
		base + "size 1\nsize 2\n",
		"version https://git-lfs.github.com/spec/v1\nsize 12\noid sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n",
	} {
		if _, ok := ParsePointer([]byte(data)); ok {
			t.Fatalf("ParsePointer accepted %q", data)
		}
	}
}

func TestContentError(t *testing.T) {
	pointer := []byte("version https://git-lfs.github.com/spec/v1\noid sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\nsize 12\n")
	err := ContentError(pointer)
	if err == nil {
		t.Fatal("ContentError returned nil for a pointer")
	}
	for _, want := range []string{"Git LFS pointer, content not fetched", `run "git lfs pull" to fetch the content`, "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "size 12"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("ContentError() = %q, want it to contain %q", err, want)
		}
	}
	if err := ContentError([]byte("not a pointer\n")); err != nil {
		t.Fatalf("ContentError() = %v for ordinary content, want nil", err)
	}
}

func TestContentErrorFileNamesTheFile(t *testing.T) {
	pointer := []byte("version https://git-lfs.github.com/spec/v1\noid sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\nsize 12\n")
	err := ContentErrorFile("audio/theme.ogg", pointer)
	e, ok := loaderr.As(err)
	if !ok {
		t.Fatalf("ContentErrorFile() = %v, want a *loaderr.Error", err)
	}
	if e.File != "audio/theme.ogg" || e.Fix != `run "git lfs pull" to fetch the content` {
		t.Fatalf("ContentErrorFile() File = %q, Fix = %q, want the path and the git lfs pull fix", e.File, e.Fix)
	}
	if !strings.HasPrefix(err.Error(), "audio/theme.ogg: Git LFS pointer, content not fetched") {
		t.Fatalf("ContentErrorFile() = %q, want it to start with the file", err)
	}
	if e, _ := loaderr.As(ContentError(pointer)); e == nil || e.File != "" {
		t.Fatalf("ContentError() = %v, want a *loaderr.Error with no File", e)
	}
	if err := ContentErrorFile("audio/theme.ogg", []byte("OggS")); err != nil {
		t.Fatalf("ContentErrorFile() = %v for ordinary content, want nil", err)
	}
}
