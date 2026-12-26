package sound_test

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

// TestSizeTagsLeaveDecodersOut checks that nsgo_noflac and nsgo_noopus each keep their decoder's module, and only that one, out of a web build (#5188).
func TestSizeTagsLeaveDecodersOut(t *testing.T) {
	if runtime.GOOS == "js" {
		t.Skip("go toolchain subprocess is unavailable on js/wasm")
	}
	for _, tc := range []struct {
		tags       string
		flac, opus bool
	}{
		{"", true, true},
		{"nsgo_noflac", false, true},
		{"nsgo_noopus", true, false},
		{"nsgo_noflac,nsgo_noopus", false, false},
	} {
		t.Run(tc.tags, func(t *testing.T) {
			cmd := exec.Command("go", "list", "-deps", "-tags", tc.tags, ".")
			cmd.Env = append(os.Environ(), "GOFLAGS=", "GOOS=js", "GOARCH=wasm")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("go list -deps: %v\n%s", err, out)
			}
			if got := strings.Contains(string(out), "github.com/mewkiz/flac"); got != tc.flac {
				t.Errorf("links the FLAC decoder: %v, want %v", got, tc.flac)
			}
			if got := strings.Contains(string(out), "github.com/thesyncim/gopus"); got != tc.opus {
				t.Errorf("links the Ogg Opus decoder: %v, want %v", got, tc.opus)
			}
		})
	}
}
