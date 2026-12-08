package storecapture

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nsgo-dev/game/pkg/gameloop"
	"github.com/nsgo-dev/game/pkg/mcp"
	"github.com/nsgo-dev/game/pkg/replay"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
)

const defaultRenderStepRate = 60

// ErrRunEnded is what a StepFunc returns, or wraps, when the game's run ends before the shot's frame: Render then fails the shot with the step the run ended at and the frame it declared.
var ErrRunEnded = errors.New("the run ended")

// CaptureFunc renders the current scene state for shot at size and returns a PNG image. scene is nil for a shot without a scene, which the game's own code draws.
type CaptureFunc func(ctx context.Context, shot Shot, size Size, scene *sceneformat.BuiltScene, step int) ([]byte, error)

// StepFunc runs once per fixed simulation step inside Render, after the optional replay.Player and sceneformat.BuiltScene have stepped; scene is nil for a shot without a scene. It returns an error wrapping ErrRunEnded when the game's run is over, such as on a game over screen, so a shot whose frame comes later fails instead of capturing it.
type StepFunc func(shot Shot, step int, dt time.Duration, scene *sceneformat.BuiltScene, input replay.ActionSource) error

type renderConfig struct {
	projectDir string
	stepRate   int
	assets     sceneformat.AssetResolver
	capture    CaptureFunc
	stepFunc   StepFunc
}

// RenderOption configures Render.
type RenderOption func(*renderConfig)

// WithProjectDir sets the project directory used to resolve shot scene and recording paths.
// When omitted, Render resolves paths relative to the current directory (".").
func WithProjectDir(dir string) RenderOption {
	return func(c *renderConfig) {
		c.projectDir = dir
	}
}

// WithStepRate sets the fixed-step simulation rate in Hz for shots without an input recording.
// Shots with a .replay.yaml recording always use the recording's own rate (default 60 Hz).
func WithStepRate(hz int) RenderOption {
	return func(c *renderConfig) {
		c.stepRate = hz
	}
}

// WithAssets sets the AssetResolver passed to sceneformat.Build when loading each shot's scene.
// When nil, Render reads project files and in-memory PNG/JPEG images from ProjectDir.
func WithAssets(assets sceneformat.AssetResolver) RenderOption {
	return func(c *renderConfig) {
		c.assets = assets
	}
}

// WithCapture overrides the frame rasterizer used on the capture frame of each shot.
// The returned bytes are still checked to be a valid PNG matching the target's exact size and aspect ratio.
func WithCapture(fn CaptureFunc) RenderOption {
	return func(c *renderConfig) {
		c.capture = fn
	}
}

// WithStepFunc attaches a callback invoked on each fixed simulation step after the optional
// replay.Player and BuiltScene have advanced.
func WithStepFunc(fn StepFunc) RenderOption {
	return func(c *renderConfig) {
		c.stepFunc = fn
	}
}

// RunOptions configures Run, the shared entry point behind `go tool game capture` and the editor's
// Build and Release screen "Capture store media" action.
type RunOptions struct {
	// ProjectDir is the project root directory (defaults to ".").
	ProjectDir string
	// PlanPath is the capture plan YAML path, relative to ProjectDir unless absolute (defaults to DefaultPlanPath).
	PlanPath string
	// OutDir is the output media directory, relative to ProjectDir unless absolute (defaults to DefaultMediaDir).
	OutDir string
	// ShotName, when non-empty, restricts the run to the single shot of that name.
	ShotName string
	// CheckOnly verifies existing images against the plan with Check without rendering them.
	CheckOnly bool
	// RenderOptions are passed to Render when CheckOnly is false.
	RenderOptions []RenderOption
}

// RunResult summarizes a completed Run call.
type RunResult struct {
	PlanPath  string
	OutDir    string
	Images    []Image
	Sequences []Sequence
	Rendered  bool
}

// Run loads a project's capture plan, optionally filters it to opts.ShotName, renders every shot
// in deterministic fixed-step mode (unless opts.CheckOnly is set), and checks the resulting images
// against the plan. Both `go tool game capture` and the editor's "Capture store media" action call Run.
func Run(ctx context.Context, opts RunOptions) (RunResult, error) {
	dir := opts.ProjectDir
	if dir == "" {
		dir = "."
	}
	planPath := opts.PlanPath
	if planPath == "" {
		planPath = DefaultPlanPath
	}
	planFile := planPath
	if !filepath.IsAbs(planFile) {
		planFile = filepath.Join(dir, filepath.FromSlash(planFile))
	}
	plan, err := LoadFile(planFile)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return RunResult{}, fmt.Errorf("capture plan %s does not exist", planFile)
		}
		return RunResult{}, err
	}
	filtered, err := plan.FilterShot(opts.ShotName)
	if err != nil {
		return RunResult{}, fmt.Errorf("shot %q not found in %s", opts.ShotName, planFile)
	}
	outDir := opts.OutDir
	if outDir == "" {
		outDir = DefaultMediaDir
	}
	media := outDir
	if !filepath.IsAbs(media) {
		media = filepath.Join(dir, filepath.FromSlash(media))
	}
	if opts.CheckOnly {
		if err := Check(filtered, dir, media); err != nil {
			return RunResult{}, err
		}
		if opts.ShotName != "" && len(filtered.Sequences()) > 0 {
			if err := CheckSequences(filtered, media); err != nil {
				return RunResult{}, err
			}
		}
		return RunResult{
			PlanPath:  planFile,
			OutDir:    media,
			Images:    filtered.Images(),
			Sequences: filtered.Sequences(),
			Rendered:  false,
		}, nil
	}
	renderOpts := make([]RenderOption, 0, len(opts.RenderOptions)+1)
	renderOpts = append(renderOpts, WithProjectDir(dir))
	renderOpts = append(renderOpts, opts.RenderOptions...)
	if err := Render(ctx, filtered, media, renderOpts...); err != nil {
		return RunResult{}, err
	}
	if err := Check(filtered, dir, media); err != nil {
		return RunResult{}, err
	}
	if len(filtered.Sequences()) > 0 {
		if err := CheckSequences(filtered, media); err != nil {
			return RunResult{}, err
		}
	}
	return RunResult{
		PlanPath:  planFile,
		OutDir:    media,
		Images:    filtered.Images(),
		Sequences: filtered.Sequences(),
		Rendered:  true,
	}, nil
}

// Render runs each shot of plan in deterministic fixed-step mode through gamedebug.StartMovie,
// validates every rendered image against its target size and aspect ratio, and writes the PNGs under out.
func Render(ctx context.Context, plan Plan, out string, opts ...RenderOption) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := plan.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(out) == "" {
		return errors.New("storecapture: output directory is empty")
	}
	cfg := renderConfig{
		projectDir: ".",
		stepRate:   defaultRenderStepRate,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.projectDir == "" {
		cfg.projectDir = "."
	}
	if cfg.stepRate <= 0 {
		return fmt.Errorf("storecapture: step rate %d must be positive", cfg.stepRate)
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return fmt.Errorf("storecapture: create output dir: %w", err)
	}

	resolver := cfg.assets
	if resolver == nil {
		resolver = projectAssetResolver{
			FSAssets: sceneformat.FSAssets{FS: os.DirFS(cfg.projectDir)},
		}
	}

	for _, shot := range plan.Shots {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := renderShot(ctx, shot, cfg, resolver, out); err != nil {
			return fmt.Errorf("shot %q: %w", shot.Name, err)
		}
	}
	return nil
}

func renderShot(ctx context.Context, shot Shot, cfg renderConfig, resolver sceneformat.AssetResolver, out string) error {
	var built *sceneformat.BuiltScene
	if shot.Scene == "" {
		if cfg.capture == nil {
			return errors.New("the shot has no scene, so the game's own code draws it: render it from a Go test with capturetest.AssertGalleryCover, or call Render with WithCapture")
		}
	} else {
		sceneFile := filepath.Join(cfg.projectDir, filepath.FromSlash(shot.Scene))
		sceneBytes, err := os.ReadFile(sceneFile)
		if err != nil {
			return err
		}
		doc, err := sceneformat.Parse(sceneBytes)
		if err != nil {
			return fmt.Errorf("parse scene %s: %w", shot.Scene, err)
		}
		if built, err = sceneformat.Build(doc, resolver); err != nil {
			return fmt.Errorf("build scene %s: %w", shot.Scene, err)
		}
	}

	var player *replay.Player
	var seed uint64
	rate := cfg.stepRate
	if shot.Recording != "" {
		recFile := filepath.Join(cfg.projectDir, filepath.FromSlash(shot.Recording))
		rec, err := replay.LoadFile(recFile)
		if err != nil {
			return err
		}
		seed = rec.Seed
		player = replay.NewPlayer(rec)
		rate = player.Rate()
	} else if shot.Seed != nil {
		seed = *shot.Seed
	}

	if shot.Frames != nil {
		return renderSequenceShot(ctx, shot, cfg, built, player, seed, rate, out)
	}

	targetSteps := 0
	if shot.Frame != nil {
		targetSteps = *shot.Frame
	} else if shot.Time != nil {
		targetSteps = int(math.Round(*shot.Time * float64(rate)))
	}
	if player != nil && targetSteps > player.TotalSteps() {
		return fmt.Errorf("frame %d is after the recording %s ends at step %d", targetSteps, shot.Recording, player.TotalSteps())
	}

	// Prepare optional deterministic eight_direction movers so recorded movement inputs move scene objects.
	movers := collectEightDirectionMovers(built)

	type renderedOutput struct {
		relPath string
		data    []byte
	}
	var outputs []renderedOutput

	var stepErr error
	stepIndex := 0
	loop := &gameloop.Loop{Rate: rate}

	fps := rate
	frames := 1
	if targetSteps > 0 {
		spf := gcd(rate, targetSteps)
		fps = rate / spf
		frames = targetSteps / spf
		loop.Update = func(dt time.Duration) {
			if stepErr != nil {
				return
			}
			stepIndex++
			if player != nil {
				player.Step()
			}
			stepEightDirectionMovers(movers, player, dt)
			if built != nil {
				built.Update(dt)
				built.Step(dt)
			}
			if cfg.stepFunc != nil {
				if err := cfg.stepFunc(shot, stepIndex, dt, built, player); err != nil {
					stepErr = err
				}
			}
		}
	} else {
		// Frame 0 captures the initial state of the scene without advancing simulation steps.
		loop.Update = func(time.Duration) {}
	}

	movieDir, err := os.MkdirTemp("", "storecapture-movie-*")
	if err != nil {
		return fmt.Errorf("create temp movie dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(movieDir) }()

	frameCall := 0
	sess, err := gamedebug.StartMovie(nil, loop, gamedebug.MovieOptions{
		Dir:    movieDir,
		FPS:    fps,
		Frames: frames,
		Seed:   seed,
		Replay: shot.Recording,
		Capture: func(context.Context) (*image.RGBA, error) {
			frameCall++
			if stepErr != nil {
				return nil, stepErr
			}
			if frameCall < frames {
				return intermediateFrameRGBA, nil
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			outputs = make([]renderedOutput, 0, len(shot.Sizes))
			for _, target := range shot.Sizes {
				size, err := target.Resolve()
				if err != nil {
					return nil, err
				}
				rel := imagePath(shot.Output, size)
				var data []byte
				if cfg.capture != nil {
					data, err = cfg.capture(ctx, shot, size, built, stepIndex)
				} else {
					data, err = renderBuiltScenePNG(built, size)
				}
				if err != nil {
					return nil, fmt.Errorf("render %s: %w", rel, err)
				}
				if err := checkPNGBytes(data, rel, size); err != nil {
					return nil, err
				}
				if shot.Name == GalleryShot {
					if err := CheckGalleryPNG(data, rel); err != nil {
						return nil, fmt.Errorf("frame %d: %w", stepIndex, err)
					}
				}
				outputs = append(outputs, renderedOutput{relPath: rel, data: data})
			}
			return intermediateFrameRGBA, nil
		},
	})
	if err != nil {
		return err
	}
	stopOnCancel := context.AfterFunc(ctx, func() {
		_, _ = sess.Stop()
	})
	_, err = sess.Wait()
	stopOnCancel()
	if stepErr != nil {
		if errors.Is(stepErr, ErrRunEnded) {
			at := "before"
			if stepIndex >= targetSteps {
				at = "at"
			}
			return fmt.Errorf("the run ended at step %d, %s frame %d: %w", stepIndex, at, targetSteps, stepErr)
		}
		return stepErr
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	for _, item := range outputs {
		dest := filepath.Join(out, filepath.FromSlash(item.relPath))
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dest, item.data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func renderSequenceShot(ctx context.Context, shot Shot, cfg renderConfig, built *sceneformat.BuiltScene, player *replay.Player, seed uint64, rate int, out string) error {
	fr := *shot.Frames
	if player != nil && fr.End > player.TotalSteps() {
		return fmt.Errorf("frame %d is after the recording %s ends at step %d", fr.End, shot.Recording, player.TotalSteps())
	}
	outFPS := fr.FPS
	if outFPS == 0 {
		if rate%30 == 0 {
			outFPS = 30
		} else {
			outFPS = rate
		}
	}
	if rate%outFPS != 0 {
		return fmt.Errorf("frames.fps %d does not evenly divide simulation step rate %d", outFPS, rate)
	}
	spf := rate / outFPS

	type seqTarget struct {
		size   Size
		relDir string
		frames [][]byte
	}
	targets := make([]seqTarget, 0, len(shot.Sizes))
	for _, t := range shot.Sizes {
		size, err := t.Resolve()
		if err != nil {
			return err
		}
		targets = append(targets, seqTarget{
			size:   size,
			relDir: sequenceDir(shot.Output, size),
		})
	}

	captureAt := func(step int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		for i := range targets {
			t := &targets[i]
			frameIdx := len(t.frames) + 1
			label := fmt.Sprintf("%s/frame-%06d.png", t.relDir, frameIdx)
			var data []byte
			var err error
			if cfg.capture != nil {
				data, err = cfg.capture(ctx, shot, t.size, built, step)
			} else {
				data, err = renderBuiltScenePNG(built, t.size)
			}
			if err != nil {
				return fmt.Errorf("render %s: %w", label, err)
			}
			if err := checkPNGBytes(data, label, t.size); err != nil {
				return err
			}
			if shot.Name == PreviewShot {
				if err := CheckPreviewPNG(data, label); err != nil {
					return fmt.Errorf("frame %d: %w", step, err)
				}
			}
			t.frames = append(t.frames, data)
		}
		return nil
	}

	if fr.Start == 0 {
		if err := captureAt(0); err != nil {
			return err
		}
	}

	movers := collectEightDirectionMovers(built)
	var stepErr error
	stepIndex := 0
	loop := &gameloop.Loop{Rate: rate}
	loop.Update = func(dt time.Duration) {
		if stepErr != nil {
			return
		}
		stepIndex++
		if player != nil {
			player.Step()
		}
		stepEightDirectionMovers(movers, player, dt)
		if built != nil {
			built.Update(dt)
			built.Step(dt)
		}
		if cfg.stepFunc != nil {
			if err := cfg.stepFunc(shot, stepIndex, dt, built, player); err != nil {
				stepErr = err
			}
		}
	}

	movieDir, err := os.MkdirTemp("", "storecapture-movie-*")
	if err != nil {
		return fmt.Errorf("create temp movie dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(movieDir) }()

	// Drive one fixed simulation step per movie tick so we can stop immediately on ErrRunEnded and capture every step in [Start, End] matching the output frame stride.
	sess, err := gamedebug.StartMovie(nil, loop, gamedebug.MovieOptions{
		Dir:    movieDir,
		FPS:    rate,
		Frames: fr.End,
		Seed:   seed,
		Replay: shot.Recording,
		Capture: func(context.Context) (*image.RGBA, error) {
			if stepErr != nil {
				return nil, stepErr
			}
			if stepIndex >= fr.Start && stepIndex <= fr.End && (stepIndex-fr.Start)%spf == 0 {
				if err := captureAt(stepIndex); err != nil {
					return nil, err
				}
			}
			return intermediateFrameRGBA, nil
		},
	})
	if err != nil {
		return err
	}
	stopOnCancel := context.AfterFunc(ctx, func() {
		_, _ = sess.Stop()
	})
	_, err = sess.Wait()
	stopOnCancel()
	if stepErr != nil {
		if errors.Is(stepErr, ErrRunEnded) {
			at := "before"
			if stepIndex >= fr.End {
				at = "at"
			}
			return fmt.Errorf("the run ended at step %d, %s frame %d: %w", stepIndex, at, fr.End, stepErr)
		}
		return stepErr
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	for _, t := range targets {
		destDir := filepath.Join(out, filepath.FromSlash(t.relDir))
		if err := os.RemoveAll(destDir); err != nil {
			return err
		}
		if err := os.MkdirAll(destDir, 0o755); err != nil {
			return err
		}
		for i, data := range t.frames {
			name := filepath.Join(destDir, fmt.Sprintf("frame-%06d.png", i+1))
			if err := os.WriteFile(name, data, 0o644); err != nil {
				return err
			}
		}
		manifestData, err := gamedebug.EncodeMovieManifest(gamedebug.MovieManifest{
			Version: gamedebug.MovieManifestVersion,
			FPS:     outFPS,
			Rate:    rate,
			Frames:  len(t.frames),
			Steps:   len(t.frames) * spf,
			Size:    gamedebug.MovieSize{Width: t.size.Width, Height: t.size.Height},
			Seed:    seed,
			Replay:  shot.Recording,
			Audio:   gamedebug.MovieAudioVideoOnly,
		})
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(destDir, "movie.yaml"), manifestData, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// renderBuiltScenePNG draws built into a core.Drawing scaled uniformly into size over the scene's
// background color and rasterizes it deterministically via mcp.RenderPNG.
func renderBuiltScenePNG(built *sceneformat.BuiltScene, size Size) ([]byte, error) {
	bg := core.RGB(0x10141f)
	if built != nil && built.HasBackground {
		bg = built.BackgroundColor
	}
	var d core.Drawing
	if built != nil {
		var vw, vh float32
		if built.Doc != nil {
			vw, vh = built.Doc.VirtualWidth, built.Doc.VirtualHeight
		}
		if vw > 0 && vh > 0 {
			sx := float64(size.Width) / float64(vw)
			sy := float64(size.Height) / float64(vh)
			scale := math.Min(sx, sy)
			ox := (float64(size.Width) - float64(vw)*scale) * 0.5
			oy := (float64(size.Height) - float64(vh)*scale) * 0.5
			d.Save().Translate(float32(ox), float32(oy)).Scale(float32(scale), float32(scale))
			built.Draw(&d)
			d.Restore()
		} else {
			built.Draw(&d)
		}
	}
	res, err := mcp.RenderPNG(&d, size.Width, size.Height, bg)
	if err != nil {
		return nil, err
	}
	return res.PNG, nil
}

// projectAssetResolver extends sceneformat.FSAssets with ImageResolver so on-disk PNG/JPEG files
// are loaded into memory as core.ImageSource{Data: ...} for deterministic software rasterization.
type projectAssetResolver struct {
	sceneformat.FSAssets
}

func (r projectAssetResolver) Image(name string) (core.ImageSource, error) {
	data, err := r.ReadFile(name)
	if err != nil {
		return core.ImageSource{}, err
	}
	return core.ImageSource{Data: data}, nil
}

type eightDirMover struct {
	obj   *sceneformat.BuiltObject
	cfg   sceneformat.EightDirectionConfig
	state sceneformat.EightDirectionState
}

func collectEightDirectionMovers(built *sceneformat.BuiltScene) []*eightDirMover {
	if built == nil || len(built.Objects) == 0 {
		return nil
	}
	ids := make([]string, 0, len(built.Objects))
	for id := range built.Objects {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []*eightDirMover
	for _, id := range ids {
		bo := built.Objects[id]
		if bo == nil || bo.Doc == nil || bo.Doc.Components == nil {
			continue
		}
		raw, ok := bo.Doc.Components["eight_direction"]
		if !ok || raw == nil {
			continue
		}
		rawMap, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		cfg := sceneformat.EightDirectionConfig{
			MaxSpeed:     float32Prop(rawMap, "maxSpeed", 120),
			Acceleration: float32Prop(rawMap, "acceleration", 800),
			Deceleration: float32Prop(rawMap, "deceleration", 1000),
			Directions:   intProp(rawMap, "directions", 8),
		}
		if cfg.Validate() != nil {
			continue
		}
		out = append(out, &eightDirMover{obj: bo, cfg: cfg})
	}
	return out
}

func stepEightDirectionMovers(movers []*eightDirMover, player replay.ActionSource, dt time.Duration) {
	if len(movers) == 0 || player == nil || dt <= 0 {
		return
	}
	axisX := readReplayAxis(player, "move_x", "moveX", "right", "left")
	axisY := readReplayAxis(player, "move_y", "moveY", "down", "up")
	sec := float32(dt.Seconds())
	for _, m := range movers {
		res, err := sceneformat.StepEightDirection(&m.state, axisX, axisY, dt, m.cfg)
		if err != nil {
			continue
		}
		m.obj.Doc.X += res.VelocityX * sec
		m.obj.Doc.Y += res.VelocityY * sec
		if m.obj.Sprite != nil {
			m.obj.Sprite.X = m.obj.Doc.X
			m.obj.Sprite.Y = m.obj.Doc.Y
		}
	}
}

func readReplayAxis(p replay.ActionSource, axisA, axisB, posAction, negAction string) float32 {
	if v := p.Axis(axisA); v != 0 {
		return float32(v)
	}
	if v := p.Axis(axisB); v != 0 {
		return float32(v)
	}
	var out float32
	if p.Pressed(posAction) {
		out += 1
	}
	if p.Pressed(negAction) {
		out -= 1
	}
	return out
}

func float32Prop(m map[string]any, key string, def float32) float32 {
	v, ok := m[key]
	if !ok {
		return def
	}
	switch n := v.(type) {
	case int:
		return float32(n)
	case int64:
		return float32(n)
	case float64:
		return float32(n)
	case float32:
		return n
	default:
		return def
	}
}

func intProp(m map[string]any, key string, def int) int {
	v, ok := m[key]
	if !ok {
		return def
	}
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return def
	}
}

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	if a <= 0 {
		return 1
	}
	return a
}

// intermediateFrameRGBA is a 1x1 RGBA image returned to gamedebug.StartMovie so multi-step
// captures advance through the fixed loop without rasterizing or re-encoding discarded frames.
var intermediateFrameRGBA = image.NewRGBA(image.Rect(0, 0, 1, 1))
