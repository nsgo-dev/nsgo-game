package gamecli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/gotoolchain"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/scriptplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload"
)

// devCommand runs the game under nsgo dev and points it at its asset directory, which the game watches to reload assets while it runs.
var devCommand = &command{
	name:        "dev",
	args:        "[dir] [nsgo dev flags]",
	summary:     "Run the game with nsgo dev, reloading its assets in the running game when they are saved",
	define:      defineDev,
	prepareArgs: normalizeDevMovieArgs,
	complete: map[string]completion{
		"assets":  filePaths,
		"scripts": filePaths,
		"scene":   filePaths,
		"movie":   filePaths,
		"replay":  filePaths,
		"":        filePaths,
	},
}

// devRun is one nsgo dev that game dev starts: the command line and what it adds to the environment.
type devRun struct {
	// args are the arguments after go: tool nsgo dev and its flags.
	args []string
	// env is added to game dev's own environment.
	env []string
	// stdout and stderr are where nsgo dev's output goes.
	stdout, stderr io.Writer
}

// startNSGoDev runs nsgo dev as run says and returns once it exits; tests replace it.
var startNSGoDev = runNSGoDev

// nativeTargets are the nsgo dev targets whose app runs on this machine and can read the asset directory; the rest run in a browser or on a device.
var nativeTargets = map[string]bool{"native": true, "tui": true}

func defineDev(a *app, fs *flag.FlagSet) func() error {
	assetsDir := fs.String("assets", "resources", "the directory, relative to the project directory, that the running game watches and its assets.Manager reads \"asset:\" URIs from, given to the game as hotreload.DevAssetsDir")
	scriptsDir := fs.String("scripts", "scripts", "the directory, relative to the project directory, that the running game watches for .ts, .tsx, and .js gameplay script hot-reloads, given to the game as hotreload.DevScriptsDir when present")
	scenePath := fs.String("scene", "", "start the game at this scene path relative to the project root, given to the game as hotreload.DevScene")
	target := fs.String("target", "", "the nsgo dev target, nsgo.yaml's dev.target when empty; assets reload on native and tui")
	fps := fs.Bool("fps", false, "show NSGo's performance monitor in the running game; when paired with -movie and a numeric rate (such as -fps 60), sets -movie-fps")
	automation := fs.Bool("automation", false, "enable NSGo automation so the editor and nsgo mcp can inspect and drive the running game")
	debug := fs.Bool("debug", false, "run the game under the Delve debugger (native target only) and print a ready VS Code or GoLand attach configuration when Delve listens")
	movieDir := fs.String("movie", "", "record deterministic fixed-rate PNG frames and movie.yaml into this directory, given to the game as gamedebug.MovieDirEnv")
	movieFPS := fs.Int("movie-fps", 60, "output frame rate in frames per second for -movie, given to the game as gamedebug.MovieFPSEnv")
	movieFrames := fs.Int("frames", 0, "stop -movie after this many frames (0 records until stopped), given to the game as gamedebug.MovieFramesEnv")
	movieReplay := fs.String("replay", "", "replay YAML file to drive -movie, given to the game as gamedebug.MovieReplayEnv")

	return func() error {
		dir, passthrough := splitDevArgs(fs.Args())
		project := dir
		if project == "" {
			project = "."
		}
		info, err := os.Stat(project)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return usagef("%s is not a directory", project)
		}

		movieFPSSet := false
		framesSet := false
		replaySet := false
		scriptsSet := false
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "movie-fps":
				movieFPSSet = true
			case "frames":
				framesSet = true
			case "replay":
				replaySet = true
			case "scripts":
				scriptsSet = true
			}
		})

		movieOut := strings.TrimSpace(*movieDir)
		if movieOut == "" {
			if movieFPSSet {
				return usagef("-movie-fps requires -movie")
			}
			if framesSet {
				return usagef("-frames requires -movie")
			}
			if replaySet {
				return usagef("-replay requires -movie")
			}
		} else {
			if *movieFPS <= 0 {
				return usagef("-movie-fps must be positive (got %d)", *movieFPS)
			}
			if *movieFrames < 0 {
				return usagef("-frames must be non-negative (got %d)", *movieFrames)
			}
		}

		targetName, androidHost := passedTarget(passthrough)
		if targetName == "" {
			targetName = *target
		}
		if targetName == "" {
			targetName = projectDevTarget(project)
		}
		if *debug && targetName != "native" {
			return usagef("-debug runs the native target under Delve, not the %s target", targetName)
		}

		args := []string{"tool", "nsgo", "dev"}
		if *target != "" {
			args = append(args, "-target", *target)
		}
		if *fps {
			args = append(args, "-fps")
		}
		if *automation {
			args = append(args, "-automation")
		}
		if *debug {
			args = append(args, "-debug")
		}
		args = append(args, passthrough...)
		if dir != "" {
			args = append(args, dir)
		}

		var env []string
		if s := strings.TrimSpace(*scenePath); s != "" {
			env = append(env, hotreload.SceneEnv+"="+filepath.ToSlash(s))
		}
		if movieOut != "" {
			absMovie, err := filepath.Abs(movieOut)
			if err != nil {
				return err
			}
			env = append(env,
				gamedebug.MovieDirEnv+"="+absMovie,
				gamedebug.MovieFPSEnv+"="+strconv.Itoa(*movieFPS),
			)
			if *movieFrames > 0 {
				env = append(env, gamedebug.MovieFramesEnv+"="+strconv.Itoa(*movieFrames))
			}
			if r := strings.TrimSpace(*movieReplay); r != "" {
				env = append(env, gamedebug.MovieReplayEnv+"="+filepath.ToSlash(r))
			}
			if *movieFrames > 0 {
				fmt.Fprintf(a.stderr, "game dev: movie mode writing %d frames at %d fps to %s (video only unless an offline audio callback is configured)\n", *movieFrames, *movieFPS, absMovie)
			} else {
				fmt.Fprintf(a.stderr, "game dev: movie mode writing %d fps frames to %s (video only unless an offline audio callback is configured)\n", *movieFPS, absMovie)
			}
		}
		assets := *assetsDir
		if !filepath.IsAbs(assets) {
			assets = filepath.Join(project, assets)
		}
		assets, err = filepath.Abs(assets)
		if err != nil {
			return err
		}
		if st, err := os.Stat(assets); err != nil || !st.IsDir() {
			fmt.Fprintf(a.stderr, "game dev: no asset directory at %s; assets will not reload\n", assets)
		} else {
			env = append(env, hotreload.AssetsDirEnv+"="+assets)
			if nativeTargets[targetName] || targetName == "android" && androidHost {
				fmt.Fprintf(a.stderr, "game dev: reloading assets from %s\n", assets)
			} else {
				fmt.Fprintf(a.stderr, "game dev: assets reload on the native and tui targets, not %s, whose app cannot read %s\n", targetName, assets)
			}
		}
		if pluginsDir, err := filepath.Abs(filepath.Join(project, filepath.FromSlash(scriptplugin.Dir))); err == nil {
			if st, err := os.Stat(pluginsDir); err == nil && st.IsDir() {
				env = append(env, hotreload.EditorPluginsDirEnv+"="+pluginsDir)
				if nativeTargets[targetName] || targetName == "android" && androidHost {
					fmt.Fprintf(a.stderr, "game dev: reloading editor plugins from %s\n", pluginsDir)
				}
			}
		}
		if sdir := strings.TrimSpace(*scriptsDir); sdir != "" {
			if !filepath.IsAbs(sdir) {
				sdir = filepath.Join(project, sdir)
			}
			if absScripts, err := filepath.Abs(sdir); err == nil {
				if st, err := os.Stat(absScripts); err == nil && st.IsDir() {
					env = append(env, hotreload.ScriptsDirEnv+"="+absScripts)
					if nativeTargets[targetName] || targetName == "android" && androidHost {
						fmt.Fprintf(a.stderr, "game dev: reloading gameplay scripts from %s\n", absScripts)
					} else {
						fmt.Fprintf(a.stderr, "game dev: gameplay scripts reload on the native and tui targets, not %s, whose app cannot read %s\n", targetName, absScripts)
					}
				} else if scriptsSet {
					fmt.Fprintf(a.stderr, "game dev: no scripts directory at %s; gameplay scripts will not reload\n", absScripts)
				}
			}
		}

		stderr := io.Writer(a.stderr)
		if *debug {
			stderr = newDelveAttachWriter(a.stderr)
		}
		return startNSGoDev(context.Background(), devRun{args: args, env: env, stdout: a.stdout, stderr: stderr})
	}
}

// normalizeDevMovieArgs lets `game dev -movie out/ -fps 60` set -movie-fps=60
// while keeping bare `game dev -fps [dir]` as the boolean performance monitor
// flag. Only leading flags (before `--` or the first positional argument) are
// inspected.
func normalizeDevMovieArgs(args []string) []string {
	valueFlags := map[string]bool{
		"assets":    true,
		"scripts":   true,
		"scene":     true,
		"target":    true,
		"movie":     true,
		"movie-fps": true,
		"frames":    true,
		"replay":    true,
	}

	hasMovie := false
	end := len(args)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" || !strings.HasPrefix(arg, "-") || arg == "-" {
			end = i
			break
		}
		name := strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-")
		name, _, hasEq := strings.Cut(name, "=")
		if name == "movie" {
			hasMovie = true
		}
		if valueFlags[name] && !hasEq && i+1 < len(args) {
			i++
		} else if name == "fps" && !hasEq && i+1 < len(args) {
			if _, err := strconv.Atoi(args[i+1]); err == nil {
				i++
			}
		}
	}
	if !hasMovie {
		return args
	}

	out := make([]string, 0, len(args))
	for i := 0; i < end; i++ {
		arg := args[i]
		name := strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-")
		flagName, val, hasEq := strings.Cut(name, "=")
		if flagName == "fps" {
			if hasEq {
				if _, err := strconv.Atoi(val); err == nil {
					out = append(out, "-movie-fps="+val)
					continue
				}
			} else if i+1 < end {
				if _, err := strconv.Atoi(args[i+1]); err == nil {
					out = append(out, "-movie-fps="+args[i+1])
					i++
					continue
				}
			}
		}
		out = append(out, arg)
		if valueFlags[flagName] && !hasEq && i+1 < end {
			i++
			out = append(out, args[i])
		}
	}
	out = append(out, args[end:]...)
	return out
}

// splitDevArgs splits what follows game dev's flags into the project directory, the first argument when it is not a flag, and the flags passed on to nsgo dev.
func splitDevArgs(args []string) (dir string, passthrough []string) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return args[0], args[1:]
	}
	return "", args
}

// passedTarget returns the -target among the flags passed on to nsgo dev, "" when there is none, and whether -android-host, which runs an Android app's Go on this machine, is set. nsgo dev parses them after game dev's own -target, so the last one there wins.
func passedTarget(args []string) (target string, androidHost bool) {
	for i := 0; i < len(args); i++ {
		name, ok := strings.CutPrefix(args[i], "-")
		if !ok {
			continue
		}
		name = strings.TrimPrefix(name, "-")
		name, value, hasValue := strings.Cut(name, "=")
		switch name {
		case "target":
			if hasValue {
				target = value
			} else if i+1 < len(args) {
				i++
				target = args[i]
			}
		case "android-host":
			on, err := strconv.ParseBool(value)
			androidHost = !hasValue || err == nil && on
		}
	}
	return target, androidHost
}

// projectDevTarget returns the dev.target of the nsgo.yaml in dir, "native" (nsgo dev's default) when it names none, names one nsgo dev does not accept, or cannot be read.
func projectDevTarget(dir string) string {
	s, err := project.ReadNSGoSettings(dir)
	if err != nil || !project.ValidDevTarget(s.DevTarget()) {
		return "native"
	}
	return s.DevTarget()
}

// runNSGoDev runs go with run's arguments in this terminal until it exits. An interrupt, Control+C, reaches nsgo dev from the terminal, which stops the app and exits, so game dev waits for it instead of exiting first.
func runNSGoDev(ctx context.Context, run devRun) error {
	cmd := gotoolchain.CommandContext(ctx, run.args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout, cmd.Stderr = run.stdout, run.stderr
	cmd.Env = gotoolchain.EnvWith(os.Environ(), run.env...)

	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go tool nsgo dev: %w", err)
	}
	return nil
}
