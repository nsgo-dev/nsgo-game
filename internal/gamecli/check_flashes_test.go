package gamecli

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
)

func writeSolidPNG(t *testing.T, path string, w, h int, c color.RGBA) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	writePNGImage(t, path, img)
}

func writePNGImage(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func writeStrobeFrames(t *testing.T, dir string, count, halfPeriod int, a, b color.RGBA) {
	t.Helper()
	for i := range count {
		c := a
		if (i/halfPeriod)%2 == 1 {
			c = b
		}
		writeSolidPNG(t, filepath.Join(dir, fmt.Sprintf("frame_%04d.png", i)), 20, 20, c)
	}
}

func TestCheckFlashesFrameDirPassesAndFails(t *testing.T) {
	black := color.RGBA{0, 0, 0, 255}
	white := color.RGBA{255, 255, 255, 255}
	gray := color.RGBA{128, 128, 128, 255}
	red := color.RGBA{255, 0, 0, 255}

	// Safe 2 Hz sequence passes.
	safeDir := filepath.Join(t.TempDir(), "safe")
	writeStrobeFrames(t, safeDir, 90, 15, black, white)
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"check", "flashes", "-fps", "60", safeDir}, a); code != 0 {
		t.Fatalf("2 Hz frames exit %d, want 0 (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "90 frames at 60 fps: no photosensitivity failures") {
		t.Fatalf("stdout = %q", stdout)
	}

	// Unsafe 5 Hz general strobe fails with flash kind and frame range.
	strobeDir := filepath.Join(t.TempDir(), "strobe")
	writeStrobeFrames(t, strobeDir, 90, 6, black, white)
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"check", "flashes", "-fps", "60", strobeDir}, a); code != 1 {
		t.Fatalf("5 Hz strobe exit %d, want 1 (stdout: %s, stderr: %s)", code, stdout, stderr)
	}
	if !strings.Contains(stderr.String(), "flash (frames ") || !strings.Contains(stderr.String(), "1 photosensitivity failure") {
		t.Fatalf("stderr = %q", stderr)
	}

	// Unsafe 5 Hz iso-luminant red strobe fails with red_flash kind.
	redDir := filepath.Join(t.TempDir(), "red")
	writeStrobeFrames(t, redDir, 90, 6, gray, red)
	a, _, stderr = newTestApp(t)
	if code := run([]string{"check", "flashes", "-fps", "60", redDir}, a); code != 1 {
		t.Fatalf("5 Hz red strobe exit %d, want 1 (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stderr.String(), "red_flash (frames ") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestCheckFlashesSinglePNGPattern(t *testing.T) {
	stripePath := filepath.Join(t.TempDir(), "stripes.png")
	img := image.NewRGBA(image.Rect(0, 0, 20, 20))
	for y := range 20 {
		for x := range 20 {
			if x%2 == 0 {
				img.SetRGBA(x, y, color.RGBA{0, 0, 0, 255})
			} else {
				img.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
			}
		}
	}
	writePNGImage(t, stripePath, img)

	a, _, stderr := newTestApp(t)
	if code := run([]string{"check", "flashes", stripePath}, a); code != 1 {
		t.Fatalf("striped PNG exit %d, want 1 (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stderr.String(), "pattern (frame 0):") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestCheckFlashesReplayDelegatesToTests(t *testing.T) {
	dir := t.TempDir()
	recPath := writeRecording(t, dir, "run.replay.yaml")

	a, stdout, stderr := newTestApp(t)
	var gotEnv []string
	var gotArgs []string
	a.nsgoEnv = func(env []string, args []string, _, errOut io.Writer) error {
		gotEnv = append([]string(nil), env...)
		gotArgs = append([]string(nil), args...)
		_, _ = io.WriteString(errOut, passingTally)
		return nil
	}

	if code := run([]string{"check", "flashes", "-run", "TestFlashReplay", "-pkg", "./pkg/demo", recPath}, a); code != 0 {
		t.Fatalf("replay delegation exit %d, want 0 (stderr: %s)", code, stderr)
	}
	wantArgs := []string{"test", "-run", "TestFlashReplay", "./pkg/demo", "-count=1"}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("nsgo args = %q, want %q", gotArgs, wantArgs)
	}
	absRec, err := filepath.Abs(recPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(gotEnv, "\n"), gametest.EnvFlashRecording+"="+absRec) {
		t.Fatalf("env = %v, want %s=%s", gotEnv, gametest.EnvFlashRecording, absRec)
	}
	if !strings.Contains(stdout.String(), "game check flashes:") {
		t.Fatalf("stdout = %q", stdout)
	}

	// Zero passing tests fails loudly so a missing test cannot pass silently.
	a, _, stderr = newTestApp(t)
	a.nsgoEnv = func(_ []string, _ []string, _, errOut io.Writer) error {
		_, _ = io.WriteString(errOut, "  0 passed, 0 failed, 0 skipped\n")
		return nil
	}
	if code := run([]string{"check", "flashes", recPath}, a); code != 1 {
		t.Fatalf("zero passing tests exit %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "no test in ./.") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestCheckFlashesReplayWithScene(t *testing.T) {
	dir := t.TempDir()
	recPath := writeRecording(t, dir, "safe.replay.yaml")
	scenePath := writeFile(t, filepath.Join(dir, "level.scene.yaml"), "version: 2\nlayers:\n  - name: main\n")

	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"check", "flashes", "-scene", scenePath, "-width", "32", "-height", "18", recPath}, a); code != 0 {
		t.Fatalf("replay with safe scene exit %d, want 0 (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "no photosensitivity failures") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestCheckFlashesErrors(t *testing.T) {
	dir := t.TempDir()
	emptyDir := filepath.Join(dir, "empty")
	if err := os.MkdirAll(emptyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	txtPath := writeFile(t, filepath.Join(dir, "notes.txt"), "hello")

	cases := []struct {
		args []string
		code int
		want string
	}{
		{[]string{"check", "flashes"}, 2, "expected one recording path"},
		{[]string{"check", "-in", dir, "flashes", emptyDir}, 2, "cannot combine -in with flashes"},
		{[]string{"check", "flashes", emptyDir}, 1, "no .png frames found"},
		{[]string{"check", "flashes", txtPath}, 1, "unsupported recording"},
		{[]string{"check", "flashes", "-viewing", "phone", emptyDir}, 2, `unknown viewing "phone"`},
		{[]string{"check", "flashes", "-red", "wcag21", emptyDir}, 2, `unknown red flash definition "wcag21"`},
		{[]string{"check", "flashes", "-area", "1.5", emptyDir}, 2, "area must lie in (0, 1]"},
		{[]string{"check", "flashes", "-area", "0", emptyDir}, 2, "-area and -grid must be positive"},
		{[]string{"check", "flashes", "-grid", "-4", emptyDir}, 2, "grid must lie in 1 to"},
		{[]string{"check", "flashes", "-area", "0.3", writeRecording(t, dir, "run.replay.yaml")}, 1, "-area apply to PNG frames and -scene renders"},
	}
	for _, tc := range cases {
		a, _, stderr := newTestApp(t)
		if code := run(tc.args, a); code != tc.code {
			t.Errorf("%q exit %d, want %d (stderr: %s)", tc.args, code, tc.code, stderr)
		}
		if !strings.Contains(stderr.String(), tc.want) {
			t.Errorf("%q stderr = %q, want %q", tc.args, stderr, tc.want)
		}
	}
}

func TestCheckFlashesAnalysisFlags(t *testing.T) {
	black := color.RGBA{0, 0, 0, 255}
	white := color.RGBA{255, 255, 255, 255}
	gray := color.RGBA{96, 96, 96, 255}
	red := color.RGBA{255, 0, 0, 255}
	dimRed := color.RGBA{200, 0, 0, 255}

	// A 5 Hz strobe over a 10x4 patch of a 20x20 frame covers 10% of the frame, but more than a quarter of a 10-degree field.
	patchDir := filepath.Join(t.TempDir(), "patch")
	for i := range 90 {
		img := image.NewRGBA(image.Rect(0, 0, 20, 20))
		for y := range 20 {
			for x := range 20 {
				c := gray
				if x < 10 && y < 4 {
					c = black
					if (i/6)%2 == 1 {
						c = white
					}
				}
				img.SetRGBA(x, y, c)
			}
		}
		writePNGImage(t, filepath.Join(patchDir, fmt.Sprintf("frame_%04d.png", i)), img)
	}
	a, _, stderr := newTestApp(t)
	if code := run([]string{"check", "flashes", patchDir}, a); code != 0 {
		t.Fatalf("10%% patch on tv viewing exit %d, want 0 (stderr: %s)", code, stderr)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"check", "flashes", "-viewing", "desktop", patchDir}, a); code != 1 {
		t.Fatalf("10%% patch on desktop viewing exit %d, want 1 (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stderr.String(), "flash (frames ") || !strings.Contains(stderr.String(), "of a 10-degree field") {
		t.Fatalf("stderr = %q", stderr)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"check", "flashes", "-area", "0.05", patchDir}, a); code != 1 {
		t.Fatalf("10%% patch under a 5%% limit exit %d, want 1 (stderr: %s)", code, stderr)
	}

	// Two reds of one chromaticity pass WCAG 2.2's red test and fail WCAG 2.0's.
	redDir := filepath.Join(t.TempDir(), "reds")
	writeStrobeFrames(t, redDir, 90, 6, red, dimRed)
	a, _, stderr = newTestApp(t)
	if code := run([]string{"check", "flashes", redDir}, a); code != 0 {
		t.Fatalf("reds under wcag22 exit %d, want 0 (stderr: %s)", code, stderr)
	}
	a, _, stderr = newTestApp(t)
	if code := run([]string{"check", "flashes", "-red", "wcag20", redDir}, a); code != 1 || !strings.Contains(stderr.String(), "red_flash (frames ") {
		t.Fatalf("reds under wcag20 exit %d, want 1 (stderr: %s)", code, stderr)
	}

	// Frames of different sizes are not one recording.
	mixedDir := filepath.Join(t.TempDir(), "mixed")
	writeSolidPNG(t, filepath.Join(mixedDir, "frame_0000.png"), 20, 20, black)
	writeSolidPNG(t, filepath.Join(mixedDir, "frame_0001.png"), 10, 20, black)
	a, _, stderr = newTestApp(t)
	if code := run([]string{"check", "flashes", mixedDir}, a); code != 1 || !strings.Contains(stderr.String(), "the first frame is 20x20") {
		t.Fatalf("mixed sizes exit %d, want 1 (stderr: %s)", code, stderr)
	}
}
