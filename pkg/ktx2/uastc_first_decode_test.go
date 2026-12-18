package ktx2_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
)

const firstDecodeEnv = "KTX2_UASTC_FIRST_DECODE_CHILD"

// TestUASTCDecodeFirstInProcess decodes a UASTC fixture as the first and only ktx2 operation of a fresh test process, because the lookup tables are initialized lazily and any earlier test in this binary would hide a decode path that skips the initialization (#4045).
func TestUASTCDecodeFirstInProcess(t *testing.T) {
	if os.Getenv(firstDecodeEnv) == "1" {
		raw, err := os.ReadFile(filepath.Join("testdata", "ref", "uastc_opaque_srgb.ktx2"))
		if err != nil {
			t.Fatal(err)
		}
		got, err := ktx2.DecodeRGBA(raw, 0)
		if err != nil {
			t.Fatalf("DecodeRGBA: %v", err)
		}
		assertImagesMatch(t, got, loadRefPNG(t, "uastc_opaque_srgb.png"), 1)
		return
	}
	switch runtime.GOOS {
	case "js", "wasip1", "ios", "android":
		t.Skipf("cannot start a child test process on %s", runtime.GOOS)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	cmd := exec.Command(exe, "-test.run=^TestUASTCDecodeFirstInProcess$", "-test.count=1")
	cmd.Env = append(os.Environ(), firstDecodeEnv+"=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child process: %v\n%s", err, out)
	}
}
