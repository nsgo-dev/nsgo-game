package gamecli

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
)

const renderTestScene = `version: 4
name: Render
environment:
  sky:
    kind: color
    color: '#3366ff'
layers:
  - name: world
    objects:
      - id: sun
        rotX: -1.2
        light:
          kind: directional
          shadows: true
      - id: box
        "y": 0.5
        mesh: box
      - id: cam
        "y": 2
        posZ: 4
        rotX: -0.4
        camera:
          projection: perspective
          current: true
`

func writeRenderProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/test\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenes", "level.scene.yaml"), []byte(renderTestScene), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRenderWritesPNGAtRequestedSize(t *testing.T) {
	dir := writeRenderProject(t)
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"render", "-in", dir, "-out", "out/shot.png", "-size", "64x40", filepath.Join(dir, "scenes", "level.scene.yaml")}, a); code != 0 {
		t.Fatalf("render exit %d (stderr: %s)", code, stderr.String())
	}
	// A relative -out resolves against the -in project directory.
	out := filepath.Join(dir, "out", "shot.png")
	if !strings.Contains(stdout.String(), out+": 64x40") {
		t.Errorf("stdout = %q, want the output path and size", stdout.String())
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatalf("open rendered PNG: %v", err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatalf("decode rendered PNG: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 64 || b.Dy() != 40 {
		t.Fatalf("PNG size = %dx%d, want 64x40", b.Dx(), b.Dy())
	}
	if r, g, b, _ := img.At(0, 0).RGBA(); r == 0 && g == 0 && b == 0 {
		t.Fatal("top-left pixel is black, want the scene's sky color")
	}
}

func TestRenderDefaultsToSceneRenderSettingsAndRespectsSizeOverride(t *testing.T) {
	dir := writeRenderProject(t)
	sceneAnamorphic := strings.Replace(renderTestScene, "environment:\n", "render:\n  resolution: [48, 32]\n  pixelAspect: 2\n  fps: 24\nenvironment:\n", 1)
	sceneSquare := strings.Replace(renderTestScene, "environment:\n", "render:\n  resolution: [48, 32]\n  pixelAspect: 1\n  fps: 24\nenvironment:\n", 1)
	anamorphicPath := filepath.Join(dir, "scenes", "anamorphic.scene.yaml")
	squarePath := filepath.Join(dir, "scenes", "square.scene.yaml")
	if err := os.WriteFile(anamorphicPath, []byte(sceneAnamorphic), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(squarePath, []byte(sceneSquare), 0o644); err != nil {
		t.Fatal(err)
	}

	decodePNG := func(rel string, wantW, wantH int) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("decode %s: %v", rel, err)
		}
		if b := img.Bounds(); b.Dx() != wantW || b.Dy() != wantH {
			t.Fatalf("%s size = %dx%d, want %dx%d", rel, b.Dx(), b.Dy(), wantW, wantH)
		}
		return data
	}

	// Without -size, game render defaults to render.resolution (48x32) and render.pixelAspect.
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"render", "-in", dir, "-out", "out/default.png", anamorphicPath}, a); code != 0 {
		t.Fatalf("render default exit %d (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), ": 48x32") {
		t.Errorf("stdout = %q, want 48x32", stdout.String())
	}
	defaultAnamorphic := decodePNG("out/default.png", 48, 32)

	aSq, _, stderrSq := newTestApp(t)
	if code := run([]string{"render", "-in", dir, "-out", "out/square.png", squarePath}, aSq); code != 0 {
		t.Fatalf("render square exit %d (stderr: %s)", code, stderrSq.String())
	}
	defaultSquare := decodePNG("out/square.png", 48, 32)
	if bytes.Equal(defaultAnamorphic, defaultSquare) {
		t.Fatal("raster render with pixelAspect 2 and pixelAspect 1 produced identical PNGs")
	}

	// With -size, explicit dimensions override render.resolution.
	a2, stdout2, stderr2 := newTestApp(t)
	if code := run([]string{"render", "-in", dir, "-out", "out/override.png", "-size", "64x40", anamorphicPath}, a2); code != 0 {
		t.Fatalf("render override exit %d (stderr: %s)", code, stderr2.String())
	}
	if !strings.Contains(stdout2.String(), ": 64x40") {
		t.Errorf("stdout = %q, want 64x40", stdout2.String())
	}
	decodePNG("out/override.png", 64, 40)

	// Path-traced render without -size honors render.resolution and render.pixelAspect.
	aPT, stdoutPT, stderrPT := newTestApp(t)
	if code := run([]string{"render", "-in", dir, "-renderer", "pathtrace", "-spp", "2", "-seed", "3", "-out", "out/pt_anamorphic.png", anamorphicPath}, aPT); code != 0 {
		t.Fatalf("pathtrace anamorphic exit %d (stderr: %s)", code, stderrPT.String())
	}
	if !strings.Contains(stdoutPT.String(), ": 48x32") {
		t.Errorf("pathtrace stdout = %q, want 48x32", stdoutPT.String())
	}
	ptAnamorphic := decodePNG("out/pt_anamorphic.png", 48, 32)

	aPTSq, _, stderrPTSq := newTestApp(t)
	if code := run([]string{"render", "-in", dir, "-renderer", "pathtrace", "-spp", "2", "-seed", "3", "-out", "out/pt_square.png", squarePath}, aPTSq); code != 0 {
		t.Fatalf("pathtrace square exit %d (stderr: %s)", code, stderrPTSq.String())
	}
	ptSquare := decodePNG("out/pt_square.png", 48, 32)
	if bytes.Equal(ptAnamorphic, ptSquare) {
		t.Fatal("pathtrace render with pixelAspect 2 and pixelAspect 1 produced identical PNGs")
	}

	// Timeline render without -size honors render.resolution and render.pixelAspect.
	timeline := writeRenderTimeline(t, dir, "pan.cutscene.yaml", renderTestPan)
	aTL, stdoutTL, stderrTL := newTestApp(t)
	if code := run([]string{"render", "-in", dir, "-timeline", timeline, "-time", "0.5", "-out", "out/tl_anamorphic.png", anamorphicPath}, aTL); code != 0 {
		t.Fatalf("timeline anamorphic exit %d (stderr: %s)", code, stderrTL.String())
	}
	if !strings.Contains(stdoutTL.String(), ": 48x32") {
		t.Errorf("timeline stdout = %q, want 48x32", stdoutTL.String())
	}
	tlAnamorphic := decodePNG("out/tl_anamorphic.png", 48, 32)

	aTLSq, _, stderrTLSq := newTestApp(t)
	if code := run([]string{"render", "-in", dir, "-timeline", timeline, "-time", "0.5", "-out", "out/tl_square.png", squarePath}, aTLSq); code != 0 {
		t.Fatalf("timeline square exit %d (stderr: %s)", code, stderrTLSq.String())
	}
	tlSquare := decodePNG("out/tl_square.png", 48, 32)
	if bytes.Equal(tlAnamorphic, tlSquare) {
		t.Fatal("timeline render with pixelAspect 2 and pixelAspect 1 produced identical PNGs")
	}
}

func TestRenderPathTraceWritesDeterministicPNG(t *testing.T) {
	dir := writeRenderProject(t)
	render := func(out, seed string) []byte {
		t.Helper()
		a, stdout, stderr := newTestApp(t)
		if code := run([]string{"render", "-in", dir, "-renderer", "pathtrace", "-spp", "2", "-seed", seed, "-out", out, "-size", "24x16", filepath.Join(dir, "scenes", "level.scene.yaml")}, a); code != 0 {
			t.Fatalf("render exit %d (stderr: %s)", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), ": 24x16") {
			t.Errorf("stdout = %q, want the output size", stdout.String())
		}
		data, err := os.ReadFile(filepath.Join(dir, out))
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("decode rendered PNG: %v", err)
		}
		if b := img.Bounds(); b.Dx() != 24 || b.Dy() != 16 {
			t.Fatalf("PNG size = %dx%d, want 24x16", b.Dx(), b.Dy())
		}
		return data
	}
	a := render("a.png", "3")
	if b := render("b.png", "3"); !bytes.Equal(a, b) {
		t.Fatal("two path-traced renders with the same seed differ")
	}
	if c := render("c.png", "4"); bytes.Equal(a, c) {
		t.Fatal("a different seed produced the same image")
	}
}

func TestRenderRejectsInvalidFlags(t *testing.T) {
	dir := writeRenderProject(t)
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"no scene", []string{"render", "-in", dir}, "expected one scene file"},
		{"size without x", []string{"render", "-in", dir, "-size", "64", "scenes/level.scene.yaml"}, "want WxH"},
		{"zero width", []string{"render", "-in", dir, "-size", "0x40", "scenes/level.scene.yaml"}, "invalid width"},
		{"bad height", []string{"render", "-in", dir, "-size", "64xabc", "scenes/level.scene.yaml"}, "invalid height"},
		{"bad shading", []string{"render", "-in", dir, "-shading", "wireframe", "scenes/level.scene.yaml"}, "invalid shading"},
		{"bad msaa", []string{"render", "-in", dir, "-msaa", "2", "scenes/level.scene.yaml"}, "msaa must be 1 or 4"},
		{"bad renderer", []string{"render", "-in", dir, "-renderer", "cycles", "scenes/level.scene.yaml"}, "invalid renderer"},
		{"pathtrace with msaa", []string{"render", "-in", dir, "-renderer", "pathtrace", "-msaa", "4", "scenes/level.scene.yaml"}, "-msaa does not apply to -renderer pathtrace"},
		{"pathtrace with shading", []string{"render", "-in", dir, "-renderer", "pathtrace", "-shading", "lit", "scenes/level.scene.yaml"}, "-shading does not apply to -renderer pathtrace"},
		{"spp with raster", []string{"render", "-in", dir, "-spp", "4", "scenes/level.scene.yaml"}, "-spp needs -renderer pathtrace"},
		{"zero spp", []string{"render", "-in", dir, "-renderer", "pathtrace", "-spp", "0", "scenes/level.scene.yaml"}, "spp must be within"},
		{"negative bounces", []string{"render", "-in", dir, "-renderer", "pathtrace", "-bounces", "-1", "scenes/level.scene.yaml"}, "bounces must be within"},
		{"zero seed", []string{"render", "-in", dir, "-renderer", "pathtrace", "-seed", "0", "scenes/level.scene.yaml"}, "seed must be positive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _, stderr := newTestApp(t)
			if code := run(tc.args, a); code != 2 {
				t.Fatalf("render exit %d, want 2 (stderr: %s)", code, stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("stderr = %q, want %q", stderr.String(), tc.want)
			}
		})
	}
}

func TestRenderUnknownCamera(t *testing.T) {
	dir := writeRenderProject(t)
	a, _, stderr := newTestApp(t)
	if code := run([]string{"render", "-in", dir, "-out", "x.png", "-camera", "missing", filepath.Join(dir, "scenes", "level.scene.yaml")}, a); code == 0 {
		t.Fatal("render with an unknown camera succeeded")
	}
	if !strings.Contains(stderr.String(), "camera not found: missing") {
		t.Fatalf("stderr = %q, want camera not found", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "x.png")); !os.IsNotExist(err) {
		t.Fatalf("x.png stat err = %v, want not written", err)
	}
}

// renderTestPan swings the camera around the box while it keeps looking at it, so every frame of a sequence sees the box from another side.
const renderTestPan = `version: 2
kind: timeline
length: 1s
tracks:
  - kind: camera
    clips:
      - start: 0s
        duration: 1s
        easing: linear
        action: move
        fromPos: [0, 2, 4]
        fromLookAt: [0, 0.5, 0]
        toPos: [4, 2, 0]
        toLookAt: [0, 0.5, 0]
`

func writeRenderTimeline(t *testing.T, dir, name, text string) string {
	t.Helper()
	path := filepath.Join(dir, "cutscenes", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRenderTimelineWritesSequence(t *testing.T) {
	dir := writeRenderProject(t)
	timeline := writeRenderTimeline(t, dir, "pan.cutscene.yaml", renderTestPan)
	scene := filepath.Join(dir, "scenes", "level.scene.yaml")
	builds := 0
	defer func(build func(*sceneformat.SceneDoc, *scene3d.Node, scenemodel.ModelResolver) (*scenemodel.Built, error)) {
		renderBuild = build
	}(renderBuild)
	renderBuild = func(doc *sceneformat.SceneDoc, root *scene3d.Node, assets scenemodel.ModelResolver) (*scenemodel.Built, error) {
		builds++
		return scenemodel.Build(doc, root, assets)
	}

	const fps, frames = 4, 4
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"render", "-in", dir, "-size", "32x24", "-timeline", timeline, "-fps", "4", "-frames", "4", "-out", "frames", scene}, a); code != 0 {
		t.Fatalf("render exit %d (stderr: %s)", code, stderr.String())
	}
	if builds != 1 {
		t.Fatalf("the sequence built the scene %d times, want once", builds)
	}
	out := filepath.Join(dir, "frames")
	if !strings.Contains(stdout.String(), out+": 4 frames at 32x24") {
		t.Errorf("stdout = %q, want the output directory and frame count", stdout.String())
	}
	data, err := os.ReadFile(filepath.Join(out, "movie.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := gamedebug.ParseMovieManifest(data)
	if err != nil {
		t.Fatalf("ParseMovieManifest: %v", err)
	}
	if m.FPS != fps || m.Frames != frames || m.Size.Width != 32 || m.Size.Height != 24 {
		t.Fatalf("movie.yaml = %+v, want %d frames at %d fps and 32x24", m, frames, fps)
	}
	pngs := make([][]byte, frames+1)
	for k := 1; k <= frames; k++ {
		if pngs[k], err = os.ReadFile(filepath.Join(out, fmt.Sprintf("frame-%06d.png", k))); err != nil {
			t.Fatal(err)
		}
		if k > 1 && bytes.Equal(pngs[k], pngs[k-1]) {
			t.Errorf("frame %d equals frame %d, want the camera track to move the view", k, k-1)
		}
	}
	if _, err := os.Stat(filepath.Join(out, fmt.Sprintf("frame-%06d.png", frames+1))); !os.IsNotExist(err) {
		t.Fatalf("frame %d stat err = %v, want only %d frames", frames+1, err, frames)
	}

	// Frame k is posed at k/fps, so it is byte-identical to a single -time render at that time, written as a fraction or in seconds.
	for k, at := range map[int]string{1: "1/4", 2: "0.5", 4: "4/4"} {
		a, _, stderr := newTestApp(t)
		single := fmt.Sprintf("single-%d.png", k)
		if code := run([]string{"render", "-in", dir, "-size", "32x24", "-timeline", timeline, "-time", at, "-out", single, scene}, a); code != 0 {
			t.Fatalf("render -time %s exit %d (stderr: %s)", at, code, stderr.String())
		}
		got, err := os.ReadFile(filepath.Join(dir, single))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, pngs[k]) {
			t.Errorf("-time %s differs from frame %d of the sequence", at, k)
		}
	}
	if builds != 4 {
		t.Fatalf("builds = %d after three single renders, want one per run", builds)
	}
}

func TestRenderTimelineRejectsInvalidFlags(t *testing.T) {
	dir := writeRenderProject(t)
	timeline := writeRenderTimeline(t, dir, "pan.cutscene.yaml", renderTestPan)
	video := writeRenderTimeline(t, dir, "intro.cutscene.yaml", "version: 1\nsource: asset:intro.mp4\n")
	outside := filepath.Join(t.TempDir(), "pan.cutscene.yaml")
	if err := os.WriteFile(outside, []byte(renderTestPan), 0o644); err != nil {
		t.Fatal(err)
	}
	scene := filepath.Join(dir, "scenes", "level.scene.yaml")
	for _, tc := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"time without timeline", []string{"-time", "1"}, 2, "need -timeline"},
		{"frames without timeline", []string{"-fps", "24", "-frames", "2", "-out", "f"}, 2, "need -timeline"},
		{"bad time", []string{"-timeline", timeline, "-time", "soon"}, 2, "invalid time"},
		{"negative time", []string{"-timeline", timeline, "-time", "-1"}, 2, "invalid time"},
		{"zero denominator", []string{"-timeline", timeline, "-time", "1/0"}, 2, "invalid time"},
		{"frames without fps", []string{"-timeline", timeline, "-frames", "2", "-out", "f"}, 2, "positive -fps"},
		{"fps without frames", []string{"-timeline", timeline, "-fps", "24"}, 2, "-fps needs -frames"},
		{"time with frames", []string{"-timeline", timeline, "-time", "1", "-fps", "24", "-frames", "2", "-out", "f"}, 2, "pass one or the other"},
		{"frames without out", []string{"-timeline", timeline, "-fps", "24", "-frames", "2"}, 2, "-frames needs -out"},
		{"video cutscene", []string{"-timeline", video}, 2, "want kind: timeline"},
		{"timeline outside project", []string{"-timeline", outside}, 1, "is not inside the project directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _, stderr := newTestApp(t)
			args := append(append([]string{"render", "-in", dir, "-size", "16x16"}, tc.args...), scene)
			if code := run(args, a); code != tc.code {
				t.Fatalf("render exit %d, want %d (stderr: %s)", code, tc.code, stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("stderr = %q, want %q", stderr.String(), tc.want)
			}
		})
	}
}

// TestRenderPathTraceSceneCameraOptics renders a scene camera whose file gives it a panorama and motion blur, which move the camera's node through a timeline.
func TestRenderPathTraceSceneCameraOptics(t *testing.T) {
	dir := writeRenderProject(t)
	timeline := writeRenderTimeline(t, dir, "pan.cutscene.yaml", renderTestPan)
	writeScene := func(name, camera string) string {
		path := filepath.Join(dir, "scenes", name)
		if err := os.WriteFile(path, []byte(strings.Replace(renderTestScene, "          current: true\n", "          current: true\n"+camera, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	plain := writeScene("plain.scene.yaml", "")
	panorama := writeScene("panorama.scene.yaml", "          panorama: {kind: equirectangular}\n")
	render := func(out string, args ...string) []byte {
		t.Helper()
		a, _, stderr := newTestApp(t)
		if code := run(append([]string{"render", "-in", dir, "-renderer", "pathtrace", "-spp", "2", "-bounces", "0", "-size", "32x16", "-out", out}, args...), a); code != 0 {
			t.Fatalf("render %v exit %d (stderr: %s)", args, code, stderr.String())
		}
		data, err := os.ReadFile(filepath.Join(dir, out))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if bytes.Equal(render("plain.png", plain), render("panorama.png", panorama)) {
		t.Error("the panorama renders as the perspective camera does")
	}
	a, _, stderr := newTestApp(t)
	if code := run([]string{"render", "-in", dir, "-size", "32x16", panorama}, a); code != 1 || !strings.Contains(stderr.String(), "only the path tracer draws") {
		t.Errorf("raster panorama exit %d (stderr: %s), want a refusal", code, stderr.String())
	}
	// The path tracer reads the frame rate of a still's motion blur from -fps.
	render("fps.png", "-camera", "cam", "-timeline", timeline, "-time", "0.5", "-fps", "12", plain)
}

func TestRenderPathTraceTimeline(t *testing.T) {
	dir := writeRenderProject(t)
	timeline := writeRenderTimeline(t, dir, "pan.cutscene.yaml", renderTestPan)
	scene := filepath.Join(dir, "scenes", "level.scene.yaml")

	a, _, stderr := newTestApp(t)
	if code := run([]string{"render", "-in", dir, "-renderer", "pathtrace", "-spp", "2", "-bounces", "1", "-seed", "3", "-size", "24x16", "-timeline", timeline, "-fps", "2", "-frames", "2", "-out", "ptframes", scene}, a); code != 0 {
		t.Fatalf("render exit %d (stderr: %s)", code, stderr.String())
	}
	f1, err := os.ReadFile(filepath.Join(dir, "ptframes", "frame-000001.png"))
	if err != nil {
		t.Fatal(err)
	}
	f2, err := os.ReadFile(filepath.Join(dir, "ptframes", "frame-000002.png"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(f1, f2) {
		t.Fatal("path-traced timeline frames 1 and 2 are identical, want camera track movement")
	}
	a2, _, stderr2 := newTestApp(t)
	if code := run([]string{"render", "-in", dir, "-renderer", "pathtrace", "-spp", "2", "-bounces", "1", "-seed", "3", "-size", "24x16", "-timeline", timeline, "-time", "1/2", "-out", "ptsingle.png", scene}, a2); code != 0 {
		t.Fatalf("render -time 1/2 exit %d (stderr: %s)", code, stderr2.String())
	}
	single, err := os.ReadFile(filepath.Join(dir, "ptsingle.png"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(single, f1) {
		t.Fatal("-time 1/2 path-traced render differs from frame 1")
	}
}

// TestRenderAuxiliaryShadings renders the scene with each auxiliary -shading name and checks the pass's background: black for depth and id instead of the sky color, mid gray for normal, and that the box drew something else.
func TestRenderAuxiliaryShadings(t *testing.T) {
	dir := writeRenderProject(t)
	for _, tc := range []struct {
		shading string
		bg      [3]uint32
	}{
		{"depth", [3]uint32{0, 0, 0}},
		{"normal", [3]uint32{0x80, 0x80, 0x80}},
		{"id", [3]uint32{0, 0, 0}},
	} {
		t.Run(tc.shading, func(t *testing.T) {
			a, _, stderr := newTestApp(t)
			out := filepath.Join(dir, "out", tc.shading+".png")
			if code := run([]string{"render", "-in", dir, "-out", out, "-size", "64x40", "-shading", tc.shading, filepath.Join(dir, "scenes", "level.scene.yaml")}, a); code != 0 {
				t.Fatalf("render exit %d (stderr: %s)", code, stderr.String())
			}
			f, err := os.Open(out)
			if err != nil {
				t.Fatalf("open rendered PNG: %v", err)
			}
			defer f.Close()
			img, err := png.Decode(f)
			if err != nil {
				t.Fatalf("decode rendered PNG: %v", err)
			}
			if r, g, b, _ := img.At(0, 0).RGBA(); [3]uint32{r >> 8, g >> 8, b >> 8} != tc.bg {
				t.Fatalf("top-left pixel = %02x%02x%02x, want the %s background %02x%02x%02x", r>>8, g>>8, b>>8, tc.shading, tc.bg[0], tc.bg[1], tc.bg[2])
			}
			if r, g, b, _ := img.At(32, 18).RGBA(); [3]uint32{r >> 8, g >> 8, b >> 8} == tc.bg {
				t.Fatalf("center pixel is the background, want the box")
			}
		})
	}
}
