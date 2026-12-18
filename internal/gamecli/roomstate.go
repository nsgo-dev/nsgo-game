package gamecli

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/roomstate"
)

// roomstateCommand generates deterministic Go room state types, view-filtered binary codecs, and client change callbacks from *.roomstate.yaml schemas, and with -check verifies that committed generated files match their schemas.
var roomstateCommand = &command{
	name:    "roomstate",
	args:    "[schema.roomstate.yaml ...]",
	summary: "Generate Go room state types and delta codecs from *.roomstate.yaml schemas, or check that the committed ones are current",
	define:  defineRoomState,
	complete: map[string]completion{
		"in":  filePaths,
		"out": filePaths,
		"":    filePaths,
	},
}

type roomstateGeneratedFile struct {
	path string
	data []byte
}

func defineRoomState(a *app, fs *flag.FlagSet) func() error {
	inPath := fs.String("in", ".", "input *.roomstate.yaml `file` or directory containing *.roomstate.yaml files")
	outPath := fs.String("out", "", "output `directory` (or .go file for a single input); defaults to the input directory")
	pkgName := fs.String("pkg", "", "override the Go package `name` (defaults to each schema's package field)")
	self := fs.Bool("self", false, "omit the pkg/online/netplay/roomstate runtime import (used when generating Go inside pkg/online/netplay/roomstate)")
	check := fs.Bool("check", false, "verify that generated files in -out are up to date without writing")
	return func() error {
		inputPaths, defaultOutDir, err := roomstateCollectInputs(*inPath, fs.Args())
		if err != nil {
			return err
		}
		if len(inputPaths) == 0 {
			return fmt.Errorf("no *.roomstate.yaml files found in %s", *inPath)
		}

		out := *outPath
		if out == "" {
			out = defaultOutDir
		}
		singleFileOut := strings.HasSuffix(out, ".go")
		if singleFileOut && len(inputPaths) != 1 {
			return usagef("-out %q targets a single file, but %d input schemas were given", out, len(inputPaths))
		}

		files := make([]roomstateGeneratedFile, 0, len(inputPaths))
		for _, p := range inputPaths {
			s, err := roomstate.LoadFile(p)
			if err != nil {
				return err
			}
			base := filepath.Base(p)
			code, err := roomstate.GenerateGo(s, roomstate.GenerateOptions{
				Package:    *pkgName,
				SourceName: base,
				Self:       *self,
			})
			if err != nil {
				return fmt.Errorf("%s: %w", p, err)
			}
			dstPath := out
			if !singleFileOut {
				dstPath = filepath.Join(out, roomstateOutputFileName(base))
			}
			files = append(files, roomstateGeneratedFile{path: dstPath, data: code})
		}

		if *check {
			return roomstateCheckFiles(files)
		}

		for _, f := range files {
			if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(f.path, f.data, 0o644); err != nil {
				return err
			}
			fmt.Fprintln(a.stdout, f.path)
		}
		return nil
	}
}

func roomstateCollectInputs(inFlag string, positional []string) ([]string, string, error) {
	if len(positional) > 0 {
		paths := make([]string, 0, len(positional))
		for _, p := range positional {
			abs, err := filepath.Abs(p)
			if err != nil {
				return nil, "", err
			}
			paths = append(paths, abs)
		}
		slices.Sort(paths)
		return paths, filepath.Dir(paths[0]), nil
	}

	info, err := os.Stat(inFlag)
	if err != nil {
		return nil, "", err
	}
	if !info.IsDir() {
		abs, err := filepath.Abs(inFlag)
		if err != nil {
			return nil, "", err
		}
		return []string{abs}, filepath.Dir(abs), nil
	}
	entries, err := os.ReadDir(inFlag)
	if err != nil {
		return nil, "", err
	}
	var paths []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".roomstate.yaml") {
			abs, err := filepath.Abs(filepath.Join(inFlag, e.Name()))
			if err != nil {
				return nil, "", err
			}
			paths = append(paths, abs)
		}
	}
	slices.Sort(paths)
	return paths, inFlag, nil
}

func roomstateOutputFileName(schemaBaseName string) string {
	stem := strings.TrimSuffix(schemaBaseName, ".roomstate.yaml")
	if stem == schemaBaseName {
		stem = strings.TrimSuffix(schemaBaseName, filepath.Ext(schemaBaseName))
	}
	return stem + "_roomstate.go"
}

func roomstateCheckFiles(files []roomstateGeneratedFile) error {
	var problems []string
	for _, f := range files {
		got, err := os.ReadFile(f.path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			problems = append(problems, f.path+" is missing")
		case err != nil:
			return err
		case !bytes.Equal(got, f.data):
			problems = append(problems, f.path+" is out of date")
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("generated room state files are stale (run game roomstate):\n%s", strings.Join(problems, "\n"))
	}
	return nil
}
