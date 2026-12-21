package gamecli

import (
	"errors"
	"flag"
	"fmt"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y/flash"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

func runCheckFlashes(a *app, args []string) error {
	fs := flag.NewFlagSet("game check flashes", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	fps := fs.Float64("fps", 0, "frame rate in Hz (default: recording rate for .replay.yaml, 60 for PNG frames)")
	scenePath := fs.String("scene", "", "render a .replay.yaml recording headlessly against this `.scene.yaml` file")
	width := fs.Int("width", 320, "render width in pixels when -scene is set")
	height := fs.Int("height", 180, "render height in pixels when -scene is set")
	pattern := fs.String("run", "Flashes", "test `regexp` to run when checking a .replay.yaml without -scene")
	pkgPattern := fs.String("pkg", "./...", "Go package `pattern` to test when checking a .replay.yaml without -scene")
	viewing := fs.String("viewing", string(flash.ViewingTV), "what -area is a share of: tv (the whole frame, ITU-R BT.1702) or desktop (the fullest 10-degree field, WCAG 2.2)")
	area := fs.Float64("area", flash.DefaultArea, "area limit, a `share` in (0, 1] of the frame or field that flashes or patterns may cover")
	grid := fs.Int("grid", flash.DefaultGrid, "analysis `cells` along a frame's longer side")
	red := fs.String("red", string(flash.RedWCAG22), "red flash definition: wcag22 (CIE 1976 u'v' chromaticity) or wcag20 (red excess)")
	fs.Usage = func() {
		fmt.Fprint(a.stderr, "usage: game check flashes [flags] <recording>\n\nCheck rendered PNG frames, a single PNG image, or a .replay.yaml input recording for photosensitive general flashes, saturated-red flashes, and regular stripe patterns (WCAG 2.3.1 / ITU-R BT.1702 / XAG 118).\n\nFlags:\n")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return flag.ErrHelp
		}
		return errUsageReported
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(a.stderr, "game check flashes: expected one recording path (directory of .png frames, .png image, or .replay.yaml)")
		fs.Usage()
		return errUsageReported
	}
	if *fps < 0 || math.IsNaN(*fps) || math.IsInf(*fps, 0) {
		fmt.Fprintf(a.stderr, "game check flashes: -fps must be a finite non-negative number, got %v\n", *fps)
		fs.Usage()
		return errUsageReported
	}
	opts := flash.Options{Viewing: flash.Viewing(*viewing), Area: *area, Grid: *grid, Red: flash.RedDefinition(*red)}
	if *area == 0 || *grid == 0 {
		fmt.Fprintf(a.stderr, "game check flashes: -area and -grid must be positive, got %v and %d\n", *area, *grid)
		fs.Usage()
		return errUsageReported
	}
	if err := opts.Validate(); err != nil {
		fmt.Fprintf(a.stderr, "game check flashes: %v\n", strings.TrimPrefix(err.Error(), "flash: "))
		fs.Usage()
		return errUsageReported
	}
	var analysisFlags []string
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "viewing", "area", "grid", "red":
			analysisFlags = append(analysisFlags, "-"+f.Name)
		}
	})
	scene := strings.TrimSpace(*scenePath)
	if scene != "" && (*width <= 0 || *height <= 0) {
		fmt.Fprintf(a.stderr, "game check flashes: -width and -height must be positive, got %dx%d\n", *width, *height)
		fs.Usage()
		return errUsageReported
	}

	target := fs.Arg(0)
	info, err := os.Stat(target)
	if err != nil {
		return err
	}

	if info.IsDir() {
		if scene != "" {
			return errors.New("flashes: -scene is only used with .replay.yaml recordings")
		}
		rate := *fps
		if rate <= 0 {
			rate = 60
		}
		opts.FrameRate = rate
		return checkFlashFrameDir(a, target, opts)
	}

	lower := strings.ToLower(target)
	switch {
	case strings.HasSuffix(lower, ".png"):
		if scene != "" {
			return errors.New("flashes: -scene is only used with .replay.yaml recordings")
		}
		rate := *fps
		if rate <= 0 {
			rate = 60
		}
		opts.FrameRate = rate
		return checkFlashPNGFile(a, target, opts)

	case strings.HasSuffix(lower, recordingExt):
		rec, err := replay.LoadFile(target)
		if err != nil {
			return err
		}
		rate := *fps
		if rate <= 0 {
			rate = float64(rec.Rate)
			if rate <= 0 {
				rate = 60
			}
		}
		if scene != "" {
			opts.FrameRate = rate
			return checkFlashReplayScene(a, target, rec, scene, *width, *height, opts)
		}
		if len(analysisFlags) > 0 {
			return fmt.Errorf("flashes: %s apply to PNG frames and -scene renders; tests checking %s set their own gametest.PhotosensitivityOptions", strings.Join(analysisFlags, ", "), target)
		}
		return checkFlashReplayTests(a, target, rate, *pattern, *pkgPattern)

	default:
		return fmt.Errorf("flashes: unsupported recording %q (expected a directory of .png frames, a .png image, or a *%s recording)", target, recordingExt)
	}
}

func checkFlashFrameDir(a *app, dir string, opts flash.Options) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var files []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if strings.HasSuffix(strings.ToLower(entry.Name()), ".png") {
			files = append(files, filepath.Join(dir, entry.Name()))
		}
	}
	if len(files) == 0 {
		return fmt.Errorf("flashes: no .png frames found in %s", dir)
	}
	an, err := flash.New(opts)
	if err != nil {
		return err
	}
	for _, path := range files {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		img, err := png.Decode(f)
		_ = f.Close()
		if err != nil {
			return fmt.Errorf("flashes: decode %s: %w", path, err)
		}
		if err := an.Add(img); err != nil {
			return fmt.Errorf("flashes: %s: %w", path, err)
		}
	}
	return reportFlashResult(a, dir, an.Report(), opts.FrameRate)
}

func checkFlashPNGFile(a *app, path string, opts flash.Options) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	img, err := png.Decode(f)
	_ = f.Close()
	if err != nil {
		return fmt.Errorf("flashes: decode %s: %w", path, err)
	}
	an, err := flash.New(opts)
	if err != nil {
		return err
	}
	if err := an.Add(img); err != nil {
		return fmt.Errorf("flashes: %s: %w", path, err)
	}
	return reportFlashResult(a, path, an.Report(), opts.FrameRate)
}

type flashesAssetResolver struct {
	sceneformat.FSAssets
}

func (r flashesAssetResolver) Image(name string) (core.ImageSource, error) {
	data, err := r.ReadFile(name)
	if err != nil {
		return core.ImageSource{}, err
	}
	return core.ImageSource{Data: data}, nil
}

func checkFlashReplayScene(a *app, recPath string, rec *replay.Recording, scenePath string, width, height int, opts flash.Options) error {
	sceneBytes, err := os.ReadFile(scenePath)
	if err != nil {
		return err
	}
	doc, err := sceneformat.Parse(sceneBytes)
	if err != nil {
		return fmt.Errorf("flashes: parse scene %s: %w", scenePath, err)
	}
	assetRoot := filepath.Dir(scenePath)
	if root, ok := editorcmd.ProjectRoot(assetRoot); ok {
		assetRoot = root
	}
	resolver := flashesAssetResolver{FSAssets: sceneformat.FSAssets{FS: os.DirFS(assetRoot)}}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		return fmt.Errorf("flashes: build scene %s: %w", scenePath, err)
	}

	bgColor := core.RGB(0x10141f)
	if built.HasBackground {
		bgColor = built.BackgroundColor
	}
	bgRGBA := color.RGBA{
		R: uint8(bgColor >> 24 & 0xff),
		G: uint8(bgColor >> 16 & 0xff),
		B: uint8(bgColor >> 8 & 0xff),
		A: uint8(bgColor & 0xff),
	}

	player := replay.NewPlayer(rec)
	dt := rec.StepDuration()
	an, err := flash.New(opts)
	if err != nil {
		return err
	}

	steps := rec.TotalSteps
	if steps <= 0 {
		steps = 1
	}
	var vw, vh float32
	if built.Doc != nil {
		vw, vh = built.Doc.VirtualWidth, built.Doc.VirtualHeight
	}

	for range steps {
		player.Step()
		built.Update(dt)
		built.Step(dt)

		var d core.Drawing
		if vw > 0 && vh > 0 {
			sx := float64(width) / float64(vw)
			sy := float64(height) / float64(vh)
			scale := math.Min(sx, sy)
			ox := (float64(width) - float64(vw)*scale) * 0.5
			oy := (float64(height) - float64(vh)*scale) * 0.5
			d.Save().Translate(float32(ox), float32(oy)).Scale(float32(scale), float32(scale))
			built.Draw(&d)
			d.Restore()
		} else {
			built.Draw(&d)
		}
		if err := an.Add(gametest.RenderOps(width, height, &d, gametest.RenderOptions{Background: bgRGBA})); err != nil {
			return fmt.Errorf("flashes: render %s: %w", scenePath, err)
		}
	}
	return reportFlashResult(a, recPath, an.Report(), opts.FrameRate)
}

func checkFlashReplayTests(a *app, recPath string, fps float64, pattern, pkgPattern string) error {
	if strings.TrimSpace(pattern) == "" {
		return errors.New("flashes: -run must name the tests that check the recording")
	}
	if strings.TrimSpace(pkgPattern) == "" {
		pkgPattern = "./..."
	}
	absRec, err := filepath.Abs(recPath)
	if err != nil {
		return err
	}
	env := []string{
		gametest.EnvFlashRecording + "=" + absRec,
		gametest.EnvFlashFPS + "=" + strconv.FormatFloat(fps, 'f', -1, 64),
	}
	fmt.Fprintf(a.stdout, "game check flashes: %s at %g fps via tests matching %q\n", recPath, fps, pattern)
	var out nsgoOutput
	if err := out.runEnv(a, env, []string{"test", "-run", pattern, pkgPattern, "-count=1"}); err != nil {
		return fmt.Errorf("flashes: tests in %s failed: %w", pkgPattern, err)
	}
	passed, ok := passedTests(out.bytes())
	switch {
	case !ok:
		return fmt.Errorf("flashes: tests in %s printed no tally of passed tests", pkgPattern)
	case passed == 0:
		return fmt.Errorf("flashes: no test in %s matching -run %q passed, so %s was not checked (pass -scene to render a scene directly)", pkgPattern, pattern, recPath)
	}
	return nil
}

func reportFlashResult(a *app, target string, rep flash.Report, fps float64) error {
	if rep.OK() {
		noun := "frames"
		if rep.Frames == 1 {
			noun = "frame"
		}
		fmt.Fprintf(a.stdout, "%s: %d %s at %g fps: no photosensitivity failures\n", target, rep.Frames, noun, fps)
		return nil
	}
	for _, w := range rep.Windows {
		fmt.Fprintf(a.stderr, "%s: %s\n", target, w.String())
	}
	if len(rep.Windows) == 1 {
		return errors.New("1 photosensitivity failure")
	}
	return fmt.Errorf("%d photosensitivity failures", len(rep.Windows))
}
