package gamecli

import (
	"errors"
	"flag"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
)

var renderCommand = &command{
	name:     "render",
	args:     "<scene.yaml>",
	summary:  "Render a 3D scene file headlessly to a PNG",
	define:   defineRender,
	complete: map[string]completion{"": filePaths},
}

// renderBuild builds the scene a timeline render poses; tests replace it to count builds.
var renderBuild = scenemodel.Build

func defineRender(a *app, fs *flag.FlagSet) func() error {
	inArg := inFlag(fs, "", "project directory from which the scene's paths start")
	outArg := outFlag(fs, "render.png", "PNG file to write, or the directory a -frames sequence is written into")
	sizeArg := fs.String("size", "1280x720", "output size in pixels as WxH (defaults to the scene's render.resolution, or 1280x720)")
	cameraArg := fs.String("camera", "", "camera object ID")
	shadingArg := fs.String("shading", "lit", "shading mode: lit, unlit, depth, normal or id")
	msaaArg := fs.Int("msaa", 1, "software renderer sample count")
	timelineArg := fs.String("timeline", "", "timeline cutscene file that poses the scene")
	timeArg := fs.String("time", "", "timeline position to render, in seconds or as a fraction such as 3/24")
	fpsArg := fs.Int("fps", 0, "frame rate of a -frames sequence, or of the motion blur of a path-traced still (default the scene's render.fps, or 24)")
	framesArg := fs.Int("frames", 0, "number of timeline frames to write; frame k is posed at k/fps seconds")
	rendererArg := fs.String("renderer", "raster", "renderer: raster (software GPU) or pathtrace (experimental offline path tracer)")
	sppArg := fs.Int("spp", 64, "path tracer samples per pixel")
	bouncesArg := fs.Int("bounces", 3, "path tracer indirect bounces")
	seedArg := fs.Uint64("seed", 1, "path tracer random seed")
	return func() error {
		if fs.NArg() != 1 {
			return usagef("expected one scene file, got %d arguments", fs.NArg())
		}
		set := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
		var width, height int
		var err error
		if set["size"] {
			parts := strings.Split(strings.ToLower(strings.TrimSpace(*sizeArg)), "x")
			if len(parts) != 2 {
				return usagef("invalid size %q, want WxH", *sizeArg)
			}
			width, err = strconv.Atoi(parts[0])
			if err != nil || width <= 0 {
				return usagef("invalid width in size %q", *sizeArg)
			}
			height, err = strconv.Atoi(parts[1])
			if err != nil || height <= 0 {
				return usagef("invalid height in size %q", *sizeArg)
			}
		}
		var shading scenemodel.Shading
		switch strings.ToLower(strings.TrimSpace(*shadingArg)) {
		case "lit":
		case "unlit":
			shading = scenemodel.ShadingUnlit
		case "depth":
			shading = scenemodel.ShadingDepth
		case "normal":
			shading = scenemodel.ShadingNormal
		case "id":
			shading = scenemodel.ShadingObjectID
		default:
			return usagef("invalid shading %q, want lit, unlit, depth, normal or id", *shadingArg)
		}
		if *msaaArg != 1 && *msaaArg != 4 {
			return usagef("msaa must be 1 or 4")
		}
		var at time.Duration
		if *timelineArg == "" {
			if *timeArg != "" || *fpsArg != 0 || *framesArg != 0 {
				return usagef("-time, -fps and -frames need -timeline")
			}
		} else {
			switch {
			case *framesArg < 0:
				return usagef("-frames must be positive")
			case *framesArg > 0 && *timeArg != "":
				return usagef("-time renders one frame; -frames poses frame k at k/fps, so pass one or the other")
			case *framesArg > 0 && *fpsArg <= 0:
				return usagef("-frames needs a positive -fps")
			case *fpsArg < 0:
				return usagef("-fps must be positive")
			case *framesArg == 0 && *fpsArg != 0 && !strings.EqualFold(strings.TrimSpace(*rendererArg), "pathtrace"):
				return usagef("-fps needs -frames")
			case *framesArg > 0 && !set["out"]:
				return usagef("-frames needs -out naming the directory to write the frames into")
			}
			if *timeArg != "" {
				if at, err = parseRenderTime(*timeArg); err != nil {
					return err
				}
			}
		}
		var pathtrace bool
		switch strings.ToLower(strings.TrimSpace(*rendererArg)) {
		case "raster":
			for _, name := range []string{"spp", "bounces", "seed"} {
				if set[name] {
					return usagef("-%s needs -renderer pathtrace", name)
				}
			}
		case "pathtrace":
			pathtrace = true
			for _, name := range []string{"msaa", "shading"} {
				if set[name] {
					return usagef("-%s does not apply to -renderer pathtrace", name)
				}
			}
			if *sppArg < 1 || *sppArg > lightbake.MaxCameraSamples {
				return usagef("spp must be within 1..%d", lightbake.MaxCameraSamples)
			}
			if *bouncesArg < 0 || *bouncesArg > lightbake.MaxCameraBounces {
				return usagef("bounces must be within 0..%d", lightbake.MaxCameraBounces)
			}
			if *seedArg == 0 {
				return usagef("seed must be positive")
			}
			if set["size"] && (width > lightbake.MaxCameraImageSize || height > lightbake.MaxCameraImageSize) {
				return usagef("size must be at most %dx%d with -renderer pathtrace", lightbake.MaxCameraImageSize, lightbake.MaxCameraImageSize)
			}
		default:
			return usagef("invalid renderer %q, want raster or pathtrace", *rendererArg)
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
		if !set["size"] {
			width, height = resolved.Render.EffectiveResolution(1280, 720)
		}
		if pathtrace && (width > lightbake.MaxCameraImageSize || height > lightbake.MaxCameraImageSize) {
			return usagef("size must be at most %dx%d with -renderer pathtrace", lightbake.MaxCameraImageSize, lightbake.MaxCameraImageSize)
		}
		out := *outArg
		if !filepath.IsAbs(out) {
			out = filepath.Join(dir, out)
		}
		opts := scenemodel.RenderImageOptions{Width: width, Height: height, CameraID: *cameraArg, Shading: shading, MSAA: *msaaArg}
		ptOpts := lightbake.CameraRenderOptions{Width: width, Height: height, Samples: *sppArg, Bounces: *bouncesArg, DirectOnly: *bouncesArg == 0, Seed: *seedArg}
		if *timelineArg == "" {
			var img *image.RGBA
			if pathtrace {
				img, err = renderPathTraced(resolved, scenemodel.NewAssets(os.DirFS(dir)), *cameraArg, ptOpts)
			} else {
				img, err = scenemodel.RenderImage(resolved, scenemodel.NewAssets(os.DirFS(dir)), opts)
			}
			if err != nil {
				return fmt.Errorf("%s: %w", rel, err)
			}
			if err := writeRenderPNG(out, img); err != nil {
				return err
			}
			fmt.Fprintf(a.stdout, "%s: %dx%d\n", out, width, height)
			return nil
		}

		timelineRel, err := projectPath(dir, *timelineArg)
		if err != nil {
			return err
		}
		timelineData, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(timelineRel)))
		if err != nil {
			return err
		}
		c, err := cutscene.Parse(timelineData)
		if err != nil {
			return fmt.Errorf("%s: %w", timelineRel, err)
		}
		if c.EffectiveKind() != cutscene.KindTimeline {
			return usagef("%s is a %s cutscene, want kind: timeline", timelineRel, c.EffectiveKind())
		}
		built, err := renderBuild(resolved, scene3d.NewScene().Root(), scenemodel.NewAssets(os.DirFS(dir)))
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		var renderer *scenemodel.ImageRenderer
		if !pathtrace {
			renderer, err = scenemodel.NewImageRenderer(built, opts)
			if err != nil {
				return fmt.Errorf("%s: %w", rel, err)
			}
			defer renderer.Close()
		}
		aspect := resolved.Render.EffectiveAspect(width, height)
		player, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Scene3D:      &cutscene.Scene3DTarget{Built: built, Doc: resolved, Aspect: aspect},
			FS:           os.DirFS(dir),
			CutscenePath: timelineRel,
		})
		if err != nil {
			return fmt.Errorf("%s: %w", timelineRel, err)
		}
		// Camera tracks and blendOut pose the player's own camera rather than a scene node, so the frame is drawn from it unless -camera names a camera object; otherwise the camera is read from the built nodes the timeline has just posed.
		timelineCamera := c.BlendOut > 0
		for _, tr := range c.Tracks {
			timelineCamera = timelineCamera || tr.Kind == cutscene.TrackCamera
		}
		timelineCamera = timelineCamera && *cameraArg == ""
		renderAt := func(at time.Duration) (*image.RGBA, error) {
			player.Seek(at)
			if pathtrace {
				if timelineCamera {
					// As in a raster render, the timeline's own camera has none of a scene camera's optics.
					if cam, ok := player.Camera3D(); ok {
						return lightbake.RenderCameraImage(built, &cam, ptOpts)
					}
				}
				c, err := resolveBuiltCamera(built, *cameraArg)
				if err != nil {
					return nil, err
				}
				fps := float64(defaultMotionBlurFPS)
				if *fpsArg > 0 {
					fps = float64(*fpsArg)
				} else if r := resolved.Render; r != nil && r.FPS != nil {
					fps = float64(*r.FPS)
				}
				cam, frameOpts := c.SceneCamera(aspect), ptOpts
				if err := frameOpts.ApplySceneCamera(c, cam, func(frames float64) (*scene3d.Camera, error) {
					player.Seek(max(0, at+time.Duration(math.Round(frames*float64(time.Second)/fps))))
					return c.SceneCamera(aspect), nil
				}); err != nil {
					return nil, err
				}
				return lightbake.RenderCameraImage(built, cam, frameOpts)
			}
			if timelineCamera {
				if cam, ok := player.Camera3D(); ok {
					return renderer.Render(&cam)
				}
			}
			return renderer.RenderSceneCamera()
		}

		if *framesArg == 0 {
			img, err := renderAt(at)
			if err != nil {
				return fmt.Errorf("%s: %w", rel, err)
			}
			if err := writeRenderPNG(out, img); err != nil {
				return err
			}
			fmt.Fprintf(a.stdout, "%s: %dx%d\n", out, width, height)
			return nil
		}
		if err := os.MkdirAll(out, 0o755); err != nil {
			return err
		}
		// Frame k is posed at k/fps, as gamedebug.RecordMovie writes frame k after stepping k frames, so it equals a -time k/fps render.
		for k := 1; k <= *framesArg; k++ {
			img, err := renderAt(renderFrameTime(int64(k), int64(*fpsArg)))
			if err != nil {
				return fmt.Errorf("%s: frame %d: %w", rel, k, err)
			}
			if err := writeRenderPNG(filepath.Join(out, fmt.Sprintf("frame-%06d.png", k)), img); err != nil {
				return err
			}
		}
		manifest, err := gamedebug.EncodeMovieManifest(gamedebug.MovieManifest{Version: gamedebug.MovieManifestVersion, FPS: *fpsArg, Rate: *fpsArg, Frames: *framesArg, Steps: *framesArg, Size: gamedebug.MovieSize{Width: width, Height: height}, Audio: gamedebug.MovieAudioVideoOnly})
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, "movie.yaml"), manifest, 0o644); err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "%s: %d frames at %dx%d\n", out, *framesArg, width, height)
		return nil
	}
}

// parseRenderTime parses -time as non-negative seconds ("1.5") or a fraction of seconds ("3/24"), rounding to the nearest nanosecond the same way renderFrameTime does.
func parseRenderTime(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if num, den, ok := strings.Cut(s, "/"); ok {
		n, errN := strconv.ParseInt(strings.TrimSpace(num), 10, 64)
		d, errD := strconv.ParseInt(strings.TrimSpace(den), 10, 64)
		if errN != nil || errD != nil || n < 0 || d <= 0 {
			return 0, usagef("invalid time %q, want non-negative seconds or a fraction such as 3/24", s)
		}
		return renderFrameTime(n, d), nil
	}
	sec, err := strconv.ParseFloat(s, 64)
	if err != nil || !(sec >= 0 && sec <= math.MaxInt64/float64(time.Second)) {
		return 0, usagef("invalid time %q, want non-negative seconds or a fraction such as 3/24", s)
	}
	return time.Duration(math.Round(sec * float64(time.Second))), nil
}

// renderFrameTime returns n/d seconds rounded to the nearest nanosecond.
func renderFrameTime(n, d int64) time.Duration {
	return time.Duration(math.Round(float64(n) * float64(time.Second) / float64(d)))
}

func writeRenderPNG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// defaultMotionBlurFPS is the frame rate a path-traced still reads a camera's motionBlur at without -fps or the scene's render.fps.
const defaultMotionBlurFPS = 24

// renderPathTraced builds doc and path-traces the camera named cameraID, or the scene's active camera when it is empty, with lightbake.RenderCameraImage.
func renderPathTraced(doc *sceneformat.SceneDoc, assets scenemodel.ModelResolver, cameraID string, opts lightbake.CameraRenderOptions) (*image.RGBA, error) {
	built, err := renderBuild(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		return nil, err
	}
	c, err := resolveBuiltCamera(built, cameraID)
	if err != nil {
		return nil, err
	}
	cam := c.SceneCamera(doc.Render.EffectiveAspect(opts.Width, opts.Height))
	if err := opts.ApplySceneCamera(c, cam, nil); err != nil {
		return nil, err
	}
	return lightbake.RenderCameraImage(built, cam, opts)
}

func resolveBuiltCamera(built *scenemodel.Built, cameraID string) (*scenemodel.Camera, error) {
	if cameraID != "" {
		for _, c := range built.Cameras {
			if c != nil && c.Object == cameraID {
				return c, nil
			}
		}
		return nil, errors.New("camera not found: " + cameraID)
	}
	c, ok := built.ActiveCameraObject()
	if !ok {
		return nil, errors.New("scene has no active camera")
	}
	return c, nil
}
