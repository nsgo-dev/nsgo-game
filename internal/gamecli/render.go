package gamecli

import (
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/game/pkg/cutscene"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/nsgo-dev/game/pkg/tooling/gamedebug"
)

var renderCommand = &command{
	name:     "render",
	args:     "<scene.yaml>",
	summary:  "Render a 3D scene file headlessly to a PNG",
	define:   defineRender,
	complete: map[string]completion{"": filePaths},
}

func defineRender(a *app, fs *flag.FlagSet) func() error {
	inArg := inFlag(fs, "", "project directory from which the scene's paths start")
	outArg := outFlag(fs, "render.png", "PNG file to write")
	sizeArg := fs.String("size", "1280x720", "output size in pixels as WxH")
	cameraArg := fs.String("camera", "", "camera object ID")
	shadingArg := fs.String("shading", "lit", "shading mode: lit or unlit")
	msaaArg := fs.Int("msaa", 1, "software renderer sample count")
	timelineArg := fs.String("timeline", "", "timeline cutscene file to pose before rendering")
	timeArg := fs.String("time", "0", "timeline position to render in seconds")
	fpsArg := fs.Int("fps", 0, "timeline frame rate when writing a sequence")
	framesArg := fs.Int("frames", 0, "number of timeline frames to write")
	return func() error {
		if fs.NArg() != 1 {
			return usagef("expected one scene file, got %d arguments", fs.NArg())
		}
		parts := strings.Split(strings.ToLower(strings.TrimSpace(*sizeArg)), "x")
		if len(parts) != 2 {
			return usagef("invalid size %q, want WxH", *sizeArg)
		}
		width, err := strconv.Atoi(parts[0])
		if err != nil || width <= 0 {
			return usagef("invalid width in size %q", *sizeArg)
		}
		height, err := strconv.Atoi(parts[1])
		if err != nil || height <= 0 {
			return usagef("invalid height in size %q", *sizeArg)
		}
		var shading scenemodel.Shading
		switch strings.ToLower(strings.TrimSpace(*shadingArg)) {
		case "lit":
		case "unlit":
			shading = scenemodel.ShadingUnlit
		default:
			return usagef("invalid shading %q, want lit or unlit", *shadingArg)
		}
		if *msaaArg != 1 && *msaaArg != 4 {
			return usagef("msaa must be 1 or 4")
		}
		dir, err := projectDir(*inArg)
		if err != nil {
			return err
		}
		rel, err := projectPath(dir, fs.Arg(0))
		if err != nil {
			return err
		}
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			return err
		}
		doc, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{File: rel})
		if err != nil {
			return err
		}
		resolved, err := sceneformat.Resolve(doc, sceneformat.FSScenes{FS: os.DirFS(dir)})
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		assets := scenemodel.NewAssets(os.DirFS(dir))
		scene := scene3d.NewScene()
		built, err := scenemodel.Build(resolved, scene.Root(), assets)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		renderer, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: width, Height: height, CameraID: *cameraArg, Shading: shading, MSAA: *msaaArg})
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		defer renderer.Close()
		if *timelineArg == "" && *fpsArg == 0 && *framesArg == 0 && strings.TrimSpace(*timeArg) == "0" {
			img, err := renderer.Render("")
			if err != nil {
				return fmt.Errorf("%s: %w", rel, err)
			}
			out := *outArg
			if !filepath.IsAbs(out) {
				out = filepath.Join(dir, out)
			}
			if err := writeRenderPNG(out, img); err != nil {
				return err
			}
			fmt.Fprintf(a.stdout, "%s: %dx%d\n", out, width, height)
			return nil
		}
		if *timelineArg == "" {
			return usagef("-time, -fps and -frames require -timeline")
		}
		timeSeconds, err := strconv.ParseFloat(strings.TrimSpace(*timeArg), 64)
		if err != nil || timeSeconds < 0 {
			return usagef("invalid time %q, want non-negative seconds", *timeArg)
		}
		timelineTime := time.Duration(timeSeconds * float64(time.Second))
		timelineData, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(*timelineArg)))
		if err != nil {
			return err
		}
		c, err := cutscene.Parse(timelineData)
		if err != nil {
			return err
		}
		if c.EffectiveKind() != cutscene.KindTimeline {
			return usagef("timeline file must be a timeline cutscene")
		}
		target := cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: resolved}, FS: os.DirFS(dir)}
		player, err := cutscene.NewTimelinePlayer(c, target)
		if err != nil {
			return err
		}
		if *framesArg == 0 {
			player.Seek(timelineTime)
			img, err := renderer.Render("")
			if err != nil {
				return err
			}
			out := *outArg
			if !filepath.IsAbs(out) {
				out = filepath.Join(dir, out)
			}
			if err := writeRenderPNG(out, img); err != nil {
				return err
			}
			fmt.Fprintf(a.stdout, "%s: %dx%d\n", out, width, height)
			return nil
		}
		if *fpsArg <= 0 {
			return usagef("-fps must be positive when writing frames")
		}
		if *framesArg < 1 {
			return usagef("-frames must be positive")
		}
		outDir := *outArg
		if !filepath.IsAbs(outDir) {
			outDir = filepath.Join(dir, outDir)
		}
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			return err
		}
		for i := 0; i < *framesArg; i++ {
			player.Seek(time.Duration(i) * time.Second / time.Duration(*fpsArg))
			img, err := renderer.Render("")
			if err != nil {
				return err
			}
			name := filepath.Join(outDir, fmt.Sprintf("frame-%06d.png", i+1))
			if err := writeRenderPNG(name, img); err != nil {
				return err
			}
		}
		manifest, err := gamedebug.EncodeMovieManifest(gamedebug.MovieManifest{Version: gamedebug.MovieManifestVersion, FPS: *fpsArg, Rate: *fpsArg, Frames: *framesArg, Steps: *framesArg, Size: gamedebug.MovieSize{Width: width, Height: height}, Audio: gamedebug.MovieAudioVideoOnly})
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(outDir, "movie.yaml"), manifest, 0o644); err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "%s: %d frames\n", outDir, *framesArg)
		return nil
	}
}

func writeRenderPNG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}
