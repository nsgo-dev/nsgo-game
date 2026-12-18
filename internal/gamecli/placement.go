package gamecli

import (
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/procgen"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

var placementVerbs = []string{"run"}

// placementCommand runs a versioned *.placement.yaml pipeline against a scene and writes its spawned prefabs, meshes and tiles into a clearly marked generated group.
var placementCommand = &command{
	name:    "placement",
	args:    "run <placement.yaml> <scene.yaml>",
	summary: "Run a procedural placement pipeline and write its generated group into a scene",
	define:  definePlacement,
	complete: map[string]completion{
		"": oneOf(placementVerbs...),
	},
}

func definePlacement(a *app, fsFlags *flag.FlagSet) func() error {
	inArg := inFlag(fsFlags, "", "project directory from which the scene's paths start (defaults to the nearest directory at or above the working directory holding game.yaml, nsgo.yaml or go.mod)")
	outArg := outFlag(fsFlags, "", "output scene `file` (defaults to updating <scene.yaml> in place)")
	layerFlag := fsFlags.String("layer", "", "target scene layer name for the generated group (defaults to the first world-space layer)")
	groupFlag := fsFlags.String("group", "", "generated group object ID (defaults to placement_<stem>)")
	tileLayerFlag := fsFlags.String("tile-layer", "", "inline tilemap layer name painted when steps spawn tiles")
	widthFlag := fsFlags.Int("width", 0, "override placement area width in cells (0 infers from the scene)")
	heightFlag := fsFlags.Int("height", 0, "override placement area height in cells (0 infers from the scene)")
	cellScaleFlag := fsFlags.Float64("cell-scale", 0, "multiply 2D placement coordinates when writing ObjectDoc positions (0 means 1)")
	dryRunFlag := fsFlags.Bool("dry-run", false, "run the placement and print counts without modifying the scene file")

	return func() error {
		if fsFlags.NArg() == 0 {
			return usagef("expected one of %s", strings.Join(placementVerbs, ", "))
		}
		verb, args := fsFlags.Arg(0), fsFlags.Args()[1:]
		if !slices.Contains(placementVerbs, verb) {
			return usagef("unknown verb %q; use %s", verb, strings.Join(placementVerbs, ", "))
		}
		for _, arg := range args {
			if strings.HasPrefix(arg, "-") {
				return usagef("%s after %s: flags go before the verb, as in game placement -out out.scene.yaml %s <placement.yaml> <scene.yaml>", arg, verb, verb)
			}
		}
		if len(args) != 2 {
			return usagef("placement run requires <placement.yaml> <scene.yaml>, got %d arguments", len(args))
		}
		if *widthFlag < 0 || *heightFlag < 0 {
			return usagef("-width and -height must be non-negative")
		}
		if math.IsNaN(*cellScaleFlag) || math.IsInf(*cellScaleFlag, 0) || *cellScaleFlag < 0 {
			return usagef("-cell-scale must be a finite non-negative number")
		}
		return runPlacementCLI(a, placementRunOptions{
			inDir:         *inArg,
			outPath:       strings.TrimSpace(*outArg),
			placementPath: args[0],
			scenePath:     args[1],
			layer:         strings.TrimSpace(*layerFlag),
			groupID:       strings.TrimSpace(*groupFlag),
			tileLayer:     strings.TrimSpace(*tileLayerFlag),
			width:         *widthFlag,
			height:        *heightFlag,
			cellScale:     float32(*cellScaleFlag),
			dryRun:        *dryRunFlag,
		})
	}
}

type placementRunOptions struct {
	inDir         string
	outPath       string
	placementPath string
	scenePath     string
	layer         string
	groupID       string
	tileLayer     string
	width         int
	height        int
	cellScale     float32
	dryRun        bool
}

func runPlacementCLI(a *app, opts placementRunOptions) error {
	dir, err := projectDir(opts.inDir)
	if err != nil {
		// Allow standalone files outside a project directory when -in is unset.
		if opts.inDir != "" {
			return err
		}
		absScene, absErr := filepath.Abs(opts.scenePath)
		if absErr != nil {
			return err
		}
		dir = filepath.Dir(absScene)
	}

	pData, err := os.ReadFile(opts.placementPath)
	if err != nil {
		return err
	}
	p, err := procgen.ParsePlacement(pData)
	if err != nil {
		return fmt.Errorf("%s: %w", opts.placementPath, err)
	}

	sData, err := os.ReadFile(opts.scenePath)
	if err != nil {
		return err
	}
	doc, err := sceneformat.ParseWith(sData, sceneformat.ParseOptions{File: opts.scenePath})
	if err != nil {
		return err
	}

	source := filepath.ToSlash(opts.placementPath)
	if rel, relErr := projectPath(dir, opts.placementPath); relErr == nil {
		source = rel
	}

	res, err := sceneformat.ApplyPlacement(doc, p, sceneformat.PlacementSceneOptions{
		FS:         os.DirFS(dir),
		Layer:      opts.layer,
		GroupID:    opts.groupID,
		Source:     source,
		Width:      opts.width,
		Height:     opts.height,
		TileLayer:  opts.tileLayer,
		CellScaleX: opts.cellScale,
		CellScaleY: opts.cellScale,
	})
	if err != nil {
		return err
	}

	outPath := opts.outPath
	if outPath == "" {
		outPath = opts.scenePath
	}

	if !opts.dryRun {
		encoded, err := sceneformat.Encode(doc)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(outPath, encoded, 0o644); err != nil {
			return err
		}
	}

	fmt.Fprintf(a.stdout, "%s: %d points (%d objects in %s, %d tiles)\n", outPath, len(res.Points), res.ObjectsPlaced, res.GroupID, res.TilesPainted)
	return nil
}
