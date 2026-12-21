package audioconv_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/audioconv"
)

// lfsPointer is a strict Git LFS pointer standing in for a WAV file whose content was not fetched.
const lfsPointer = "version https://git-lfs.github.com/spec/v1\noid sha256:1111111111111111111111111111111111111111111111111111111111111111\nsize 4096\n"

// TestReadWAVFileReportsUnfetchedLFSPointer checks that a WAV file that is an unfetched Git LFS pointer is reported as a *loaderr.Error naming the file and the git lfs pull fix, not as a broken RIFF header.
func TestReadWAVFileReportsUnfetchedLFSPointer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "theme.wav")
	if err := os.WriteFile(path, []byte(lfsPointer), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := audioconv.ReadWAVFile(path)
	e, ok := loaderr.As(err)
	if !ok {
		t.Fatalf("ReadWAVFile() = %v, want a *loaderr.Error", err)
	}
	if e.File != path || e.Fix != `run "git lfs pull" to fetch the content` || !strings.Contains(e.Problem, "Git LFS pointer, content not fetched") {
		t.Fatalf("ReadWAVFile() = %#v, want the unfetched-pointer error for %s", e, path)
	}

	// The stream decoder has no file to name, but still says what the bytes are.
	_, err = audioconv.DecodeWAV(strings.NewReader(lfsPointer))
	if e, ok := loaderr.As(err); !ok || e.File != "" || !strings.Contains(e.Problem, "Git LFS pointer") {
		t.Fatalf("DecodeWAV() = %v, want the unfetched-pointer error without a file", err)
	}
}

// TestDecodeWAVLongNonWAVStreamIsNotAPointer checks that a stream which starts like a pointer but runs past the pointer size limit is still reported as not RIFF/WAVE.
func TestDecodeWAVLongNonWAVStreamIsNotAPointer(t *testing.T) {
	long := lfsPointer + strings.Repeat("\n", 2048)
	_, err := audioconv.DecodeWAV(bytes.NewReader([]byte(long)))
	if err == nil || strings.Contains(err.Error(), "Git LFS") || !strings.Contains(err.Error(), "not a RIFF/WAVE stream") {
		t.Fatalf("DecodeWAV() = %v, want the not-RIFF/WAVE error", err)
	}
}
