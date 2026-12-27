//go:build !(js && wasm)

// Command backendparity renders deterministic software references for the 7-scene
// 3D backend visual parity corpus and compares captured GPU backend PNGs (such as
// WebGPU and WebGL2 frames produced by tools/backendparity/wasm in Chromium)
// against those references using pkg/gametest parity metrics and tolerances.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

type captureMeta struct {
	API     gpu.GraphicsAPI   `json:"api"`
	Adapter string            `json:"adapter"`
	Width   int               `json:"width"`
	Height  int               `json:"height"`
	Errors  map[string]string `json:"errors,omitempty"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "backendparity: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("backendparity", flag.ContinueOnError)
	compareDir := fs.String("compare", "", "directory containing meta.json and <scene>.png frames captured from a GPU backend")
	dumpRefsDir := fs.String("dump-refs", "", "write software reference PNGs for the parity corpus to this directory")
	diffDir := fs.String("diff-dir", os.Getenv(gametest.EnvParityDiffDir), "directory where side-by-side diff PNGs and JSON reports are written on failure")
	requireAPI := fs.String("require-api", "", "fail if meta.json api does not match this expected GraphicsAPI (e.g. webgpu or webgl2)")
	width := fs.Int("width", scenemodel.BackendParityWidth, "render width in pixels")
	height := fs.Int("height", scenemodel.BackendParityHeight, "render height in pixels")
	writeAll := fs.Bool("write-all-diffs", false, "write composite PNGs and JSON reports even for passing scenes")
	allowFailScenes := fs.String("allow-fail-scenes", "", "comma-separated scene names permitted to fail due to tracked upstream backend issues (metrics and diff artifacts are still emitted)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	allowedFail := make(map[string]bool)
	for _, s := range strings.Split(*allowFailScenes, ",") {
		if name := strings.TrimSpace(s); name != "" {
			allowedFail[name] = true
		}
	}

	if *dumpRefsDir == "" && *compareDir == "" {
		return errors.New("specify -compare <dir> and/or -dump-refs <dir>")
	}

	corpus, err := scenemodel.BackendParityCorpus(*width, *height)
	if err != nil {
		return err
	}

	refs := make(map[string]*image.RGBA, len(corpus))
	for _, scene := range corpus {
		img, err := scenemodel.RenderBackendParitySoftware(scene, *width, *height)
		if err != nil {
			return fmt.Errorf("render software reference %s: %w", scene.Name, err)
		}
		refs[scene.Name] = img
		if *dumpRefsDir != "" {
			outPath := filepath.Join(*dumpRefsDir, scene.Name+".png")
			if err := gametest.WritePNG(outPath, img); err != nil {
				return fmt.Errorf("write reference %s: %w", outPath, err)
			}
		}
	}

	if *compareDir == "" {
		fmt.Printf("wrote %d software reference PNG(s) to %s\n", len(corpus), *dumpRefsDir)
		return nil
	}

	metaPath := filepath.Join(*compareDir, "meta.json")
	metaBytes, err := os.ReadFile(metaPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", metaPath, err)
	}
	var meta captureMeta
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return fmt.Errorf("parse %s: %w", metaPath, err)
	}
	if meta.API == "" {
		return fmt.Errorf("%s reports empty graphics api", metaPath)
	}
	if req := strings.TrimSpace(*requireAPI); req != "" && string(meta.API) != req {
		return fmt.Errorf("backend API mismatch: got %q, want %q (adapter=%q)", meta.API, req, meta.Adapter)
	}

	tol := gametest.DefaultBackendParityTolerance(meta.API)
	var (
		sceneFailures []string
		artifactErrs  []string
	)

	fmt.Printf("Comparing %d corpus scenes against software reference (api=%s adapter=%q)\n", len(corpus), meta.API, meta.Adapter)
	for _, scene := range corpus {
		if sceneErr := strings.TrimSpace(meta.Errors[scene.Name]); sceneErr != "" {
			if allowedFail[scene.Name] {
				fmt.Printf("  XFAIL %-23s backend error (tracked upstream): %s\n", scene.Name, sceneErr)
				continue
			}
			sceneFailures = append(sceneFailures, fmt.Sprintf("%s: backend render error: %s", scene.Name, sceneErr))
			fmt.Printf("  FAIL %-24s backend error: %s\n", scene.Name, sceneErr)
			continue
		}
		actPath := filepath.Join(*compareDir, scene.Name+".png")
		actImg, err := gametest.ReadPNG(actPath)
		if err != nil {
			sceneFailures = append(sceneFailures, fmt.Sprintf("%s: read captured PNG %s: %v", scene.Name, actPath, err))
			fmt.Printf("  FAIL %-24s missing PNG: %v\n", scene.Name, err)
			continue
		}

		refImg := refs[scene.Name]
		metrics := gametest.CompareImages(refImg, actImg, tol)
		violations := gametest.CheckParity(metrics, tol)
		status := "PASS"
		if len(violations) > 0 {
			if allowedFail[scene.Name] {
				status = "XFAIL"
			} else {
				status = "FAIL"
				sceneFailures = append(sceneFailures, fmt.Sprintf("%s: %s", scene.Name, strings.Join(violations, "; ")))
			}
		}
		fmt.Printf("  %-5s %-23s RMSE=%6.3f SSIM=%.4f maxDiff=%3d exceeding=%5.2f%% nonDom=%.3f\n",
			status, scene.Name, metrics.RMSE, metrics.SSIM, metrics.MaxChannelDiff, metrics.ExceedingRatio*100, metrics.NonDominantRatio)

		if len(violations) > 0 || *writeAll {
			outDir := strings.TrimSpace(*diffDir)
			if outDir == "" {
				outDir = filepath.Join(*compareDir, "diffs")
			}
			cPath, rPath, werr := gametest.WriteParityArtifacts(outDir, scene.Name, meta.API, refImg, actImg, metrics, tol, violations)
			if werr != nil {
				artifactErrs = append(artifactErrs, fmt.Sprintf("%s: write diff artifacts: %v", scene.Name, werr))
			} else if len(violations) > 0 {
				fmt.Printf("        diff: %s (%s)\n", cPath, rPath)
			}
		}
	}

	if len(sceneFailures) > 0 || len(artifactErrs) > 0 {
		var parts []string
		if len(sceneFailures) > 0 {
			parts = append(parts, fmt.Sprintf("%d/%d scene(s) failed visual parity on %s:\n  - %s",
				len(sceneFailures), len(corpus), meta.API, strings.Join(sceneFailures, "\n  - ")))
		}
		if len(artifactErrs) > 0 {
			parts = append(parts, fmt.Sprintf("artifact write errors:\n  - %s", strings.Join(artifactErrs, "\n  - ")))
		}
		return errors.New(strings.Join(parts, "\n"))
	}
	return nil
}
