package gamecli

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/gameserver/loadtest"
)

// loadtestCommand validates loadtest.yaml or builds and runs a project's cmd/loadtest headless network load-test bots.
var loadtestCommand = &command{
	name:        "loadtest",
	args:        "run|check [loadtest.yaml]",
	summary:     "Validate loadtest.yaml or build and run a project's cmd/loadtest headless network load-test bots",
	define:      defineLoadtest,
	prepareArgs: normalizeLoadtestArgs,
	complete: map[string]completion{
		"dir": filePaths,
		"out": filePaths,
		"":    oneOf("run", "check"),
	},
}

// normalizeLoadtestArgs allows flags to appear either before or after the run/check verb (for example `game loadtest run -out report.yaml loadtest.yaml`).
func normalizeLoadtestArgs(args []string) []string {
	if len(args) < 2 {
		return args
	}
	verb := args[0]
	if verb != "run" && verb != "check" {
		return args
	}
	var flags, rest []string
	rest = append(rest, verb)
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			rest = append(rest, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flags = append(flags, arg)
			if !strings.Contains(arg, "=") && i+1 < len(args) {
				name := strings.TrimLeft(arg, "-")
				if name != "h" && name != "help" {
					i++
					flags = append(flags, args[i])
				}
			}
			continue
		}
		rest = append(rest, arg)
	}
	return append(flags, rest...)
}

func defineLoadtest(a *app, fs *flag.FlagSet) func() error {
	cmdPkg := fs.String("cmd", "./cmd/loadtest", "the Go package path of the project's load-test runner to build and run")
	dir := fs.String("dir", ".", "the project `directory` containing go.mod and -cmd")
	outPath := outFlag(fs, "", "write the YAML load-test report to this `file` (empty writes YAML to stdout)")
	target := fs.String("target", "", "override target in loadtest.yaml")
	udpPubKey := fs.String("udp-pubkey", "", "override udpPublicKey in loadtest.yaml")
	metricsURL := fs.String("metrics-url", "", "override metricsURL in loadtest.yaml")
	clients := fs.Int("clients", 0, "override clients in loadtest.yaml when positive")
	duration := fs.Duration("duration", 0, "override duration in loadtest.yaml when positive")
	rampUp := fs.Duration("ramp-up", 0, "override rampUp in loadtest.yaml")

	return func() error {
		args := fs.Args()
		if len(args) == 0 {
			return usagef("expected run or check")
		}
		verb := args[0]
		if verb != "run" && verb != "check" {
			return usagef("unknown verb %q; use run or check", verb)
		}
		if len(args) > 2 {
			return usagef("game loadtest %s takes at most one config file argument, got %d", verb, len(args)-1)
		}
		if *cmdPkg == "" {
			return usagef("-cmd must name a Go package such as ./cmd/loadtest")
		}
		if *clients < 0 {
			return usagef("-clients must be 0 or more, not %d", *clients)
		}
		if *duration < 0 {
			return usagef("-duration must be 0 or more, not %s", *duration)
		}
		if *rampUp < 0 {
			return usagef("-ramp-up must be 0 or more, not %s", *rampUp)
		}

		cfgPath := loadtest.FileName
		if len(args) == 2 {
			cfgPath = args[1]
		} else if *dir != "" && *dir != "." {
			cfgPath = filepath.Join(*dir, loadtest.FileName)
		}

		cfg, err := loadtest.LoadFile(cfgPath)
		if err != nil {
			return err
		}

		visited := make(map[string]bool)
		fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })

		effective := cfg
		if *target != "" {
			effective.Target = *target
		}
		if *udpPubKey != "" {
			effective.UDPPublicKey = *udpPubKey
		}
		if visited["metrics-url"] {
			effective.MetricsURL = *metricsURL
		}
		if *clients > 0 {
			effective.Clients = *clients
		}
		if *duration > 0 {
			effective.Duration = *duration
		}
		if visited["ramp-up"] {
			effective.RampUp = *rampUp
		}
		if err := effective.Validate(); err != nil {
			return err
		}

		if verb == "check" {
			fmt.Fprintf(a.stdout, "game loadtest: %s is valid (%d clients, script %s, target %s, duration %s)\n",
				cfgPath, effective.Clients, effective.Script, effective.Target, effective.Duration)
			return nil
		}

		absCfg, err := filepath.Abs(cfgPath)
		if err != nil {
			return err
		}
		goArgs := []string{"run", *cmdPkg, "-config", absCfg}
		if *outPath != "" && *outPath != "-" {
			absOut, err := filepath.Abs(*outPath)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
				return err
			}
			goArgs = append(goArgs, "-out", absOut)
		}
		if *target != "" {
			goArgs = append(goArgs, "-target", *target)
		}
		if *udpPubKey != "" {
			goArgs = append(goArgs, "-udp-pubkey", *udpPubKey)
		}
		if visited["metrics-url"] {
			goArgs = append(goArgs, "-metrics-url", *metricsURL)
		}
		if *clients > 0 {
			goArgs = append(goArgs, "-clients", fmt.Sprintf("%d", *clients))
		}
		if *duration > 0 {
			goArgs = append(goArgs, "-duration", (*duration).String())
		}
		if visited["ramp-up"] {
			goArgs = append(goArgs, "-ramp-up", (*rampUp).String())
		}

		runDir := *dir
		if runDir == "" {
			runDir = "."
		}
		if err := a.goRun(runDir, goArgs, a.stdout, a.stderr); err != nil {
			return fmt.Errorf("loadtest runner %s failed: %w", *cmdPkg, err)
		}
		return nil
	}
}

// Keep time imported cleanly for duration flag formatting.
var _ = time.Second
