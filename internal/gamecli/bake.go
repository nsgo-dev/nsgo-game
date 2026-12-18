package gamecli

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

var bakeVerbs = []string{"csg", "lightmaps"}

// bakeCommand bakes scene-authored procedural geometry (such as CSG blockouts) into static asset files
// or bakes scene lightmaps and light probes into a *.lightmaps.yaml sidecar beside the scene.
var bakeCommand = &command{
	name:    "bake",
	args:    "<csg|lightmaps> <scene.yaml> [object]",
	summary: "Bake a scene's CSG subtree into a .glb model or bake scene lightmaps and light probes",
	define:  defineBake,
	complete: map[string]completion{
		"":        oneOf(bakeVerbs...),
		"format":  oneOf("rgbm", "hdr"),
		"denoise": oneOf("atrous", "bilateral", "none"),
	},
}

func defineBake(a *app, fsFlags *flag.FlagSet) func() error {
	inArg := inFlag(fsFlags, "", "project directory from which the scene's paths start (defaults to the nearest directory at or above the working directory holding game.yaml, nsgo.yaml or go.mod)")
	outArg := outFlag(fsFlags, "", "output .glb `file` for csg or output .lightmaps.yaml sidecar `file` for lightmaps (defaults beside the scene)")
	resFlag := fsFlags.Int("res", 512, "lightmap atlas resolution in texels (lightmaps)")
	tpuFlag := fsFlags.Float64("texels-per-unit", 8, "lightmap texels per world unit (lightmaps)")
	samplesFlag := fsFlags.Int("samples", 64, "path-tracing samples per texel (lightmaps)")
	bouncesFlag := fsFlags.Int("bounces", 2, "indirect light bounces (lightmaps)")
	paddingFlag := fsFlags.Int("padding", 2, "chart gutter padding in texels (lightmaps)")
	formatFlag := fsFlags.String("format", "rgbm", "lightmap atlas format: rgbm or hdr (lightmaps)")
	directionalFlag := fsFlags.Bool("directional", false, "bake companion L1 SH directional lightmap atlases (lightmaps)")
	denoiseFlag := fsFlags.String("denoise", "atrous", "post-bake denoise filter: atrous, bilateral, or none (lightmaps)")
	seedFlag := fsFlags.Uint64("seed", 1, "deterministic path-tracer RNG seed (lightmaps)")
	noProbesFlag := fsFlags.Bool("no-probes", false, "skip baking a LightProbeGrid for dynamic objects (lightmaps)")

	return func() error {
		if fsFlags.NArg() == 0 {
			return usagef("expected one of %s", strings.Join(bakeVerbs, ", "))
		}
		verb, args := fsFlags.Arg(0), fsFlags.Args()[1:]
		if !slices.Contains(bakeVerbs, verb) {
			return usagef("unknown verb %q; use %s", verb, strings.Join(bakeVerbs, ", "))
		}
		for _, arg := range args {
			if strings.HasPrefix(arg, "-") {
				return usagef("%s after %s: flags go before the verb, as in game bake -out out %s", arg, verb, verb)
			}
		}

		switch verb {
		case "csg":
			if len(args) != 2 {
				return usagef("bake csg requires <scene.yaml> <object>, got %d arguments", len(args))
			}
			return runBakeCSG(a, *inArg, *outArg, args[0], args[1])
		case "lightmaps":
			if len(args) != 1 {
				return usagef("bake lightmaps requires <scene.yaml>, got %d arguments", len(args))
			}
			opts := lightbake.DefaultOptions()
			opts.Resolution = *resFlag
			opts.TexelsPerUnit = float32(*tpuFlag)
			opts.Samples = *samplesFlag
			opts.Bounces = *bouncesFlag
			opts.DirectOnly = *bouncesFlag == 0
			opts.Padding = *paddingFlag
			opts.Format = lightbake.AtlasFormat(strings.ToLower(strings.TrimSpace(*formatFlag)))
			opts.Directional = *directionalFlag
			opts.Denoise = lightbake.DenoiseMode(strings.ToLower(strings.TrimSpace(*denoiseFlag)))
			opts.Seed = *seedFlag
			opts.GenerateProbeGrid = !*noProbesFlag
			return runBakeLightmaps(a, *inArg, *outArg, args[0], opts)
		default:
			return usagef("unknown verb %q; use %s", verb, strings.Join(bakeVerbs, ", "))
		}
	}
}

func runBakeCSG(a *app, inDir, outArg, scenePath, objectID string) error {
	dir, err := projectDir(inDir)
	if err != nil {
		return err
	}
	relScene, err := projectPath(dir, scenePath)
	if err != nil {
		return err
	}
	if !fs.ValidPath(relScene) {
		return fmt.Errorf("invalid scene path %q", scenePath)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	data, err := root.ReadFile(relScene)
	if err != nil {
		return err
	}
	doc, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{File: scenePath})
	if err != nil {
		return err
	}
	target := findSceneObject(doc, objectID)
	if target == nil {
		return fmt.Errorf("%s: object %q not found", scenePath, objectID)
	}
	if target.CSG == nil {
		return fmt.Errorf("%s: object %q has no csg block", scenePath, objectID)
	}

	fsys := root.FS()
	resolved := doc
	if doc.RefersToScenes() {
		resolved, err = sceneformat.Resolve(doc, sceneformat.FSScenes{FS: fsys})
		if err != nil {
			return fmt.Errorf("%s: %w", scenePath, err)
		}
	}

	outPath := strings.TrimSpace(outArg)
	var relModel string
	if outPath == "" {
		if objectID == "" || objectID == "." || objectID == ".." || strings.ContainsAny(objectID, "/\\") {
			return usagef("object ID %q cannot be used as a default .glb file name; pass -out", objectID)
		}
		relModel = path.Join(path.Dir(relScene), objectID+".glb")
		outPath = filepath.Join(filepath.Dir(scenePath), objectID+".glb")
	} else {
		relModel, err = projectPath(dir, outPath)
		if err != nil {
			return err
		}
	}
	if !fs.ValidPath(relModel) {
		return fmt.Errorf("invalid output path %q", outPath)
	}
	if !strings.HasSuffix(strings.ToLower(relModel), ".glb") {
		return usagef("-out %q must end with .glb", outPath)
	}

	glb, tris, err := scenemodel.BakeCSG(resolved, objectID, scenemodel.NewAssets(fsys))
	if err != nil {
		return fmt.Errorf("%s: %w", scenePath, err)
	}

	if err := writeRootFileAtomic(root, relModel, glb, 0o644); err != nil {
		return err
	}

	// Replace the CSG subtree with a model: reference, preserving any non-CSG children.
	// Subdivision is already baked into the GLB, and subdivide cannot be combined with model.
	target.CSG = nil
	target.Subdivide = nil
	target.Model = relModel
	target.Children = stripCSGChildren(target.Children)

	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		return fmt.Errorf("%s: encode baked scene: %w", scenePath, err)
	}
	scenePerm := os.FileMode(0o644)
	if info, statErr := root.Stat(relScene); statErr == nil {
		scenePerm = info.Mode().Perm()
	}
	if err := writeRootFileAtomic(root, relScene, encoded, scenePerm); err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "%s: %d triangles; updated %s\n", outPath, tris, scenePath)
	return nil
}

func runBakeLightmaps(a *app, inDir, outArg, scenePath string, opts lightbake.Options) error {
	dir, err := projectDir(inDir)
	if err != nil {
		return err
	}
	relScene, err := projectPath(dir, scenePath)
	if err != nil {
		return err
	}
	if !fs.ValidPath(relScene) {
		return fmt.Errorf("invalid scene path %q", scenePath)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	data, err := root.ReadFile(relScene)
	if err != nil {
		return err
	}
	doc, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{File: scenePath})
	if err != nil {
		return err
	}

	fsys := root.FS()
	resolved := doc
	if doc.RefersToScenes() {
		resolved, err = sceneformat.Resolve(doc, sceneformat.FSScenes{FS: fsys})
		if err != nil {
			return fmt.Errorf("%s: %w", scenePath, err)
		}
	}

	outPath := strings.TrimSpace(outArg)
	var relSidecar string
	if outPath != "" {
		relSidecar, err = projectPath(dir, outPath)
		if err != nil {
			return err
		}
		if !fs.ValidPath(relSidecar) {
			return fmt.Errorf("invalid output path %q", outPath)
		}
		lower := strings.ToLower(relSidecar)
		if !strings.HasSuffix(lower, ".lightmaps.yaml") && !strings.HasSuffix(lower, ".lightmaps.yml") {
			return usagef("-out %q must end with .lightmaps.yaml or .lightmaps.yml", outPath)
		}
		opts.SidecarPath = relSidecar
	} else if doc.Lightmaps != "" {
		opts.SidecarPath = doc.Lightmaps
	} else {
		opts.SidecarPath = render3d.LightmapSidecarPath(relScene)
	}

	res, err := lightbake.BakeScene(resolved, scenemodel.NewAssets(fsys), relScene, opts)
	if err != nil {
		return fmt.Errorf("%s: %w", scenePath, err)
	}
	if err := res.WriteToRoot(root); err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "%s: %d atlas(es), %d object(s), %d texels, %d probe(s)\n",
		res.SidecarPath, res.Stats.Atlases, res.Stats.Objects, res.Stats.CoveredTexels, res.Stats.Probes)
	return nil
}

// writeRootFileAtomic writes data to rel inside root via a sibling temporary
// file and atomic rename, ensuring parent directories exist within root.
func writeRootFileAtomic(root *os.Root, rel string, data []byte, perm os.FileMode) (err error) {
	if !fs.ValidPath(rel) {
		return fmt.Errorf("invalid project path %q", rel)
	}
	dir := path.Dir(rel)
	if dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmpRel := path.Join(dir, "."+path.Base(rel)+".tmp-"+hex.EncodeToString(suffix[:]))
	f, err := root.OpenFile(tmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, root.Remove(tmpRel))
		}
	}()
	_, werr := f.Write(data)
	if cerr := f.Close(); werr != nil || cerr != nil {
		return errors.Join(werr, cerr)
	}
	return root.Rename(tmpRel, rel)
}

func findSceneObject(doc *sceneformat.SceneDoc, id string) *sceneformat.ObjectDoc {
	var found *sceneformat.ObjectDoc
	for li := range doc.Layers {
		sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			if o.ID == id {
				found = o
				return false
			}
			return true
		})
		if found != nil {
			return found
		}
	}
	return nil
}

func stripCSGChildren(children []sceneformat.ObjectDoc) []sceneformat.ObjectDoc {
	var kept []sceneformat.ObjectDoc
	for _, ch := range children {
		if ch.CSG != nil {
			continue
		}
		kept = append(kept, ch)
	}
	return kept
}
