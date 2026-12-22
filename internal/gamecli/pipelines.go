package gamecli

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload"
	"gopkg.in/yaml.v3"
)

// scanPipelineManifestProblems walks dir and strictly validates every *.pipelines.yaml
// file with render3d.LoadPipelineManifest, returning one structured diagnostic line per error.
func scanPipelineManifestProblems(dir string) ([]string, error) {
	var paths []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if p != dir && (project.SkipDir(name) || name == "node_modules" || name == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), render3d.PipelineManifestExt) {
			paths = append(paths, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(paths)
	var problems []string
	for _, p := range paths {
		if _, err := render3d.LoadPipelineManifest(p); err != nil {
			problems = append(problems, err.Error())
		}
	}
	return problems, nil
}

// runAssetsPipelines implements `game assets pipelines [flags] [dir]`: statically
// derives a deterministic *.pipelines.yaml manifest from the project's scenes,
// prefabs, materials, and 3D particle emitter definitions.
func runAssetsPipelines(a *app, args []string) error {
	fs := flag.NewFlagSet("game assets pipelines", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	inDir := fs.String("in", "", "project directory to scan for scenes, prefabs, materials, and particles3d (defaults to current directory)")
	outPath := fs.String("out", "", "output *.pipelines.yaml file path (prints YAML to stdout when empty)")
	appKey := fs.String("app-key", "", "optional appKey version tag recorded in the manifest (defaults to game.yaml appVersion when present)")
	check := fs.Bool("check", false, "verify that -out exists and matches the derived manifest without modifying it")
	includeMirrored := fs.Bool("mirrored", false, "also emit clockwise front-face variants for negatively scaled instances")
	fs.Usage = func() {
		fmt.Fprint(a.stderr, "usage: game assets pipelines [flags] [dir]\n\nDerive a deterministic *.pipelines.yaml pipeline variant manifest from a project's scenes, prefabs, materials, and 3D particle emitters.\n\nFlags:\n")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return flag.ErrHelp
		}
		return errUsageReported
	}
	dir := strings.TrimSpace(*inDir)
	switch {
	case dir != "" && fs.NArg() > 0:
		fmt.Fprintln(a.stderr, "game assets pipelines: specify either -in or a positional directory, not both")
		fs.Usage()
		return errUsageReported
	case fs.NArg() > 1:
		fmt.Fprintf(a.stderr, "game assets pipelines: expected at most one directory, got %d\n", fs.NArg())
		fs.Usage()
		return errUsageReported
	case fs.NArg() == 1:
		dir = fs.Arg(0)
	case dir == "":
		dir = "."
	}
	out := strings.TrimSpace(*outPath)
	if *check && out == "" {
		fmt.Fprintln(a.stderr, "game assets pipelines: -check requires -out")
		fs.Usage()
		return errUsageReported
	}

	manifest, err := deriveProjectPipelineManifest(dir, strings.TrimSpace(*appKey), *includeMirrored)
	if err != nil {
		return err
	}
	encoded, err := render3d.EncodePipelineManifest(manifest)
	if err != nil {
		return err
	}

	if *check {
		existing, err := os.ReadFile(out)
		if err != nil {
			if os.IsNotExist(err) {
				return fmt.Errorf("pipelines manifest %s does not exist; run `game assets pipelines -in %s -out %s`", out, dir, out)
			}
			return err
		}
		if _, err := render3d.ParsePipelineManifest(existing); err != nil {
			return fmt.Errorf("pipelines manifest %s is invalid: %w", out, err)
		}
		normExisting := bytes.ReplaceAll(existing, []byte("\r\n"), []byte("\n"))
		normEncoded := bytes.ReplaceAll(encoded, []byte("\r\n"), []byte("\n"))
		if !bytes.Equal(normExisting, normEncoded) {
			return fmt.Errorf("pipelines manifest %s is out of date; rerun `game assets pipelines -in %s -out %s`", out, dir, out)
		}
		fmt.Fprintf(a.stdout, "%s up to date (%d variants)\n", out, len(manifest.Variants))
		return nil
	}

	if out == "" {
		_, err := a.stdout.Write(encoded)
		return err
	}
	if err := render3d.SavePipelineManifest(out, manifest); err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "wrote %s (%d variants)\n", out, len(manifest.Variants))
	return nil
}

func deriveProjectPipelineManifest(dir, appKey string, includeMirrored bool) (*render3d.PipelineManifest, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}
	if appKey == "" {
		if raw, err := os.ReadFile(filepath.Join(dir, project.FileName)); err == nil {
			if pf, err := project.Parse(raw); err == nil && pf.AppVersion != "" {
				appKey = pf.AppVersion
			}
		}
	}

	var (
		scenePaths    []string
		prefabPaths   []string
		materialPaths []string
		particlePaths []string
	)
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if p != dir && (project.SkipDir(name) || name == "node_modules" || name == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		switch {
		case strings.HasSuffix(name, ".scene.yaml") || strings.HasSuffix(name, ".scene.yml"):
			scenePaths = append(scenePaths, p)
		case strings.HasSuffix(name, ".prefab.yaml") || strings.HasSuffix(name, ".prefab.yml"):
			prefabPaths = append(prefabPaths, p)
		case strings.HasSuffix(name, ".material.yaml"):
			materialPaths = append(materialPaths, p)
		case strings.HasSuffix(name, ".particles3d.yaml"):
			particlePaths = append(particlePaths, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(scenePaths)
	slices.Sort(prefabPaths)
	slices.Sort(materialPaths)
	slices.Sort(particlePaths)

	var scenes []*sceneformat.SceneDoc
	for _, p := range scenePaths {
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		doc, err := sceneformat.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		scenes = append(scenes, doc)
	}
	var prefabs []*sceneformat.SceneDoc
	for _, p := range prefabPaths {
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		doc, err := sceneformat.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		prefabs = append(prefabs, doc)
	}

	var materials []*resource.Material
	var customMaterialVariants []render3d.PipelineVariant
	for _, p := range materialPaths {
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		if isResourceMaterialYAML(raw) {
			rm, rerr := resource.ParseAs[*resource.Material](raw)
			if rerr != nil {
				return nil, loaderr.WithFile(rerr, p)
			}
			if rm != nil {
				materials = append(materials, rm)
			}
			continue
		}
		if rm, rerr := resource.ParseAs[*resource.Material](raw); rerr == nil && rm != nil {
			materials = append(materials, rm)
			continue
		}
		def, herr := hotreload.ParseMaterialFile(p, raw)
		if herr != nil {
			return nil, herr
		}
		v := variantFromMaterialDef(def)
		customMaterialVariants = append(customMaterialVariants, v)
		if includeMirrored && v.FrontFace != "cw" {
			mirrored := v
			mirrored.FrontFace = "cw"
			customMaterialVariants = append(customMaterialVariants, mirrored)
		}
	}

	// Load through the project file system so the point caches and models a definition names resolve against dir, not the working directory.
	projectFS := os.DirFS(dir)
	assets := scenemodel.NewAssets(projectFS)
	var emitters []*particles.Emitter3D
	var particleConfigs []particles.Emitter3DConfig
	for _, p := range particlePaths {
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return nil, err
		}
		cfg, err := particles.LoadConfig3DFSWith(projectFS, filepath.ToSlash(rel), particles.Config3DOptions{ResolveMeshSurface: assets.ParticleMeshSurface})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		particleConfigs = append(particleConfigs, cfg)
		emitters = append(emitters, particles.NewEmitter3D(cfg))
	}

	manifest := scenemodel.DerivePipelineManifest(scenes, prefabs, materials, scenemodel.PipelineDeriveOptions{
		AppKey:          appKey,
		Assets:          assets,
		Emitters:        emitters,
		ParticleConfigs: particleConfigs,
		IncludeMirrored: includeMirrored,
	})
	for _, v := range customMaterialVariants {
		manifest.Add(v)
	}
	manifest.Sort()
	return manifest, nil
}

// isResourceMaterialYAML returns true when raw declares top-level `type: material`,
// so parse errors on resource.Material files are reported directly rather than
// masked by the hotreload.MaterialDef fallback parser.
func isResourceMaterialYAML(raw []byte) bool {
	var header struct {
		Type string `yaml:"type"`
	}
	if err := yaml.Unmarshal(raw, &header); err != nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(header.Type), string(resource.KindMaterial))
}

func variantFromMaterialDef(def *hotreload.MaterialDef) render3d.PipelineVariant {
	blend := def.Blend
	if blend == "" {
		blend = "opaque"
	}
	cull := def.Cull
	if cull == "" {
		cull = "back"
	}
	frontFace := def.FrontFace
	if frontFace == "" {
		frontFace = "ccw"
	}
	dc := "less"
	switch def.DepthCompare {
	case "never", "less", "equal", "greater", "always":
		dc = def.DepthCompare
	case "lessEqual":
		dc = "less_equal"
	case "notEqual":
		dc = "not_equal"
	case "greaterEqual":
		dc = "greater_equal"
	}
	var dw *bool
	if def.DepthWrite != nil {
		v := *def.DepthWrite
		dw = &v
	} else {
		v := blend == "opaque"
		dw = &v
	}
	return render3d.PipelineVariant{
		Kind:         render3d.PipelineKindMesh,
		Shading:      "lit",
		Blend:        blend,
		Cull:         cull,
		FrontFace:    frontFace,
		DepthWrite:   dw,
		DepthCompare: dc,
	}
}
