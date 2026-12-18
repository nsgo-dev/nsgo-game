package gamecli

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// depsCommand lists every resource and scene file a scene depends on, resolved,
// deduplicated, and sorted by kind and path.
var depsCommand = &command{
	name:    "deps",
	args:    "<scene>",
	summary: "List the assets and scenes a scene file depends on",
	define:  defineDeps,
	complete: map[string]completion{
		"": filePaths,
	},
}

func defineDeps(a *app, fs *flag.FlagSet) func() error {
	inArg := inFlag(fs, "", "project directory (defaults to the nearest directory at or above the scene holding game.yaml, nsgo.yaml or go.mod)")
	asJSON := fs.Bool("json", false, "print dependencies as JSON")

	return func() error {
		if fs.NArg() != 1 {
			return usagef("expected one scene file, got %d arguments", fs.NArg())
		}
		sceneArg := fs.Arg(0)
		dir, relPath, err := resolveSceneProject(strings.TrimSpace(*inArg), sceneArg)
		if err != nil {
			return err
		}
		resolver := project.NewResolver(os.DirFS(dir)).ForScene(relPath)
		doc, err := resolver.Scene(relPath)
		if err != nil {
			return err
		}
		deps, err := sceneformat.Dependencies(doc, resolver)
		if err != nil {
			return err
		}
		if *asJSON {
			if deps == nil {
				deps = []sceneformat.Dependency{}
			}
			enc := json.NewEncoder(a.stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(deps)
		}
		for _, d := range deps {
			fmt.Fprintf(a.stdout, "%s\t%s\n", d.Kind, d.Path)
		}
		return nil
	}
}

func resolveSceneProject(in, sceneArg string) (dir, relPath string, err error) {
	if in != "" {
		dir, err = projectDir(in)
		if err != nil {
			return "", "", err
		}
		relPath, err = projectPath(dir, sceneArg)
		if err != nil {
			// Also allow sceneArg already written relative to -in.
			candidate := filepath.Join(dir, filepath.FromSlash(sceneArg))
			if _, serr := os.Stat(candidate); serr == nil {
				relPath, err = projectPath(dir, candidate)
			}
			if err != nil {
				return "", "", err
			}
		}
		return dir, relPath, nil
	}

	absScene, err := filepath.Abs(sceneArg)
	if err != nil {
		return "", "", err
	}
	for d := filepath.Dir(absScene); ; {
		for _, marker := range []string{project.FileName, project.NSGoFileName, "go.mod"} {
			if _, serr := os.Stat(filepath.Join(d, marker)); serr == nil {
				relPath, rerr := projectPath(d, absScene)
				if rerr != nil {
					return "", "", rerr
				}
				return d, relPath, nil
			}
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	dir, err = projectDir("")
	if err != nil {
		return "", "", err
	}
	if rel, rerr := projectPath(dir, absScene); rerr == nil {
		return dir, rel, nil
	}
	root := filepath.Dir(absScene)
	relPath, err = projectPath(root, absScene)
	return root, relPath, err
}
