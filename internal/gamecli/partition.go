package gamecli

import (
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// partitionCommand splits a scene file that declares a partition section into
// deterministic per-cell scene YAML fragments and a partition manifest under a
// generated build directory (defaulting to .game/partition/<scene>).
var partitionCommand = &command{
	name:    "partition",
	args:    "<scene.yaml>",
	summary: "Partition a scene with a partition section into deterministic per-cell YAML fragments and a manifest under .game/partition",
	define:  definePartition,
	complete: map[string]completion{
		"": filePaths,
	},
}

func definePartition(a *app, fsFlags *flag.FlagSet) func() error {
	inArg := inFlag(fsFlags, "", "project directory from which the scene's paths start (defaults to the nearest directory at or above the working directory holding game.yaml, nsgo.yaml or go.mod)")
	outArg := outFlag(fsFlags, "", "output `directory` for generated partition manifest and cell fragments (defaults to .game/partition/<scene>)")

	return func() error {
		if fsFlags.NArg() != 1 {
			return usagef("expected one scene file, got %d arguments", fsFlags.NArg())
		}
		dir, err := projectDir(*inArg)
		if err != nil {
			return err
		}
		scenePath := fsFlags.Arg(0)
		relScene, err := projectPath(dir, scenePath)
		if err != nil {
			return err
		}
		out := strings.TrimSpace(*outArg)
		if out == "" {
			out = defaultPartitionOutputDir(dir, relScene)
		}
		cells, files, err := partitionOneScene(dir, scenePath, relScene, out)
		if err != nil {
			return err
		}
		fmt.Fprintf(a.stdout, "%s: %d cells (%d files)\n", out, cells, files)
		return nil
	}
}

func defaultPartitionOutputDir(projectDir, relScene string) string {
	stem := strings.TrimSuffix(relScene, ".scene.yaml")
	stem = strings.TrimSuffix(stem, ".scene.yml")
	stem = strings.TrimSuffix(stem, ".yaml")
	stem = strings.TrimSuffix(stem, ".yml")
	stem = strings.TrimPrefix(path.Clean(stem), "./")
	return filepath.Join(projectDir, ".game", "partition", filepath.FromSlash(stem))
}

func partitionOneScene(dir, scenePath, relScene, outDir string) (cellCount, fileCount int, err error) {
	data, err := os.ReadFile(scenePath)
	if err != nil {
		return 0, 0, err
	}
	doc, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{File: scenePath})
	if err != nil {
		return 0, 0, err
	}
	resolved := doc
	if doc.RefersToScenes() {
		resolved, err = sceneformat.Resolve(doc, sceneformat.FSScenes{FS: os.DirFS(dir)})
		if err != nil {
			return 0, 0, fmt.Errorf("%s: %w", scenePath, err)
		}
	}
	if resolved.Partition == nil {
		return 0, 0, fmt.Errorf("%s declares no partition section", scenePath)
	}
	res, err := sceneformat.PartitionScene(resolved, partitionOptions(dir, relScene))
	if err != nil {
		return 0, 0, fmt.Errorf("%s: %w", scenePath, err)
	}
	written, err := sceneformat.WritePartition(res, outDir)
	if err != nil {
		return 0, 0, err
	}
	return len(res.Manifest.Cells), len(written), nil
}

// partitionOptions returns the options `game partition` and `game release` partition the scene at relScene, a slash-separated path from the project root dir, with: its models load from the project's files, so a model object is placed by the extent of its geometry rather than by its pivot.
func partitionOptions(dir, relScene string) sceneformat.PartitionOptions {
	return sceneformat.PartitionOptions{Source: relScene, Resolver: sceneformat.FSAssets{FS: os.DirFS(dir)}}
}

// partitionProjectScenes scans dir for *.scene.yaml / *.scene.yml files that
// declare a partition section and writes their generated cell fragments under
// <dir>/.game/partition/<scene>, called automatically during game release.
func partitionProjectScenes(dir string, stdout io.Writer) error {
	var scenes []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if p != dir && (strings.HasPrefix(name, ".") || name == "dist" || name == "node_modules" || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		lower := strings.ToLower(d.Name())
		if strings.HasSuffix(lower, ".scene.yaml") || strings.HasSuffix(lower, ".scene.yml") {
			scenes = append(scenes, p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	slices.Sort(scenes)
	for _, scenePath := range scenes {
		data, err := os.ReadFile(scenePath)
		if err != nil {
			return err
		}
		doc, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{File: scenePath})
		if err != nil {
			continue // leave non-partition syntax errors to game check
		}
		resolved := doc
		if doc.RefersToScenes() {
			r, rerr := sceneformat.Resolve(doc, sceneformat.FSScenes{FS: os.DirFS(dir)})
			if rerr != nil {
				continue
			}
			resolved = r
		}
		if resolved.Partition == nil {
			continue
		}
		rel, err := filepath.Rel(dir, scenePath)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		outDir := defaultPartitionOutputDir(dir, relSlash)
		res, err := sceneformat.PartitionScene(resolved, partitionOptions(dir, relSlash))
		if err != nil {
			return fmt.Errorf("%s: %w", scenePath, err)
		}
		written, err := sceneformat.WritePartition(res, outDir)
		if err != nil {
			return err
		}
		if stdout != nil {
			fmt.Fprintf(stdout, "partitioned %s -> %s (%d cells, %d files)\n", relSlash, outDir, len(res.Manifest.Cells), len(written))
		}
	}
	return nil
}
